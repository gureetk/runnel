// SPDX-License-Identifier: GPL-3.0-or-later

package discover

// precomposed writes a letter and the marks after it as the one character
// that Unicode has for them, as names in multicast DNS have to be (RFC 6762,
// section 16). Other systems can write "é" as two characters. It is Unicode's
// form NFC but for what a server's name will hardly have: marks that are not
// in Unicode's order, or stand behind one that joins no letter, and the
// characters, most of them old forms of Chinese ones, that NFC replaces by
// others. Go's standard library does not hold the tables for those.
func precomposed(s string) string {
	var out []rune
	for _, c := range s {
		switch c { // signs that are letters
		case '\u212a':
			c = 'K'
		case '\u212b':
			c = 'Å'
		case '\u2126':
			c = 'Ω'
		}
		if len(out) > 0 {
			if one := compose(out[len(out)-1], c); one != 0 {
				out[len(out)-1] = one
				continue
			}
		}
		out = append(out, c)
	}
	return string(out)
}

// compose returns the character for a letter and the mark after it, or 0.
func compose(letter, mark rune) rune {
	// Korean syllables are made by arithmetic (the Unicode Standard, section
	// 3.12).
	const first, vowel, last, syllable = 0x1100, 0x1161, 0x11a7, 0xac00
	switch l, v, t := letter-first, mark-vowel, mark-last; {
	case 0 <= l && l < 19 && 0 <= v && v < 21:
		return syllable + (l*21+v)*28
	case syllable <= letter && letter < syllable+11172 && (letter-syllable)%28 == 0 && 0 < t && t < 28:
		return letter + t
	}
	for _, m := range marks {
		if m.mark != mark {
			continue
		}
		for pairs := m.pairs; pairs != ""; {
			from, one, rest := two(pairs)
			if from == letter {
				return one
			}
			pairs = rest
		}
	}
	return 0
}

// two takes the first two characters off a string.
func two(s string) (a, b rune, rest string) {
	for i, c := range s {
		switch {
		case i == 0:
			a = c
		case b == 0:
			b = c
		default:
			return a, b, s[i:]
		}
	}
	return a, b, ""
}

// marks are the pairs that Unicode 15.1 composes: for each mark, letters
// without it, each before the one with it.
var marks = []struct {
	mark  rune
	pairs string
}{
	{'\u0300', "AÀEÈIÌOÒUÙaàeèiìoòuùÜǛüǜNǸnǹЕЀИЍеѐиѝĒḔēḕŌṐōṑWẀwẁÂẦâầĂẰăằÊỀêềÔỒôồƠỜơờƯỪưừYỲyỳἀἂἁἃἈἊἉἋἐἒἑἓἘἚἙἛἠἢἡἣἨἪἩἫἰἲἱἳἸἺἹἻὀὂὁὃὈὊὉὋὐὒὑὓὙὛὠὢὡὣὨὪὩὫαὰεὲηὴιὶοὸυὺωὼΑᾺΕῈΗῊ\u1fbf\u1fcdϊῒΙῚ\u1ffe\u1fddϋῢΥῪ\u00a8\u1fedΟῸΩῺ"},
	{'\u0301', "AÁEÉIÍOÓUÚYÝaáeéiíoóuúyýCĆcćLĹlĺNŃnńRŔrŕSŚsśZŹzźÜǗüǘGǴgǵÅǺåǻÆǼæǽØǾøǿ\u00a8\u0385ΑΆΕΈΗΉΙΊΟΌΥΎΩΏϊΐαάεέηήιίϋΰοόυύωώϒϓГЃКЌгѓкќÇḈçḉĒḖēḗÏḮïḯKḰkḱMḾmḿÕṌõṍŌṒōṓPṔpṕŨṸũṹWẂwẃÂẤâấĂẮăắÊẾêếÔỐôốƠỚơớƯỨưứἀἄἁἅἈἌἉἍἐἔἑἕἘἜἙἝἠἤἡἥἨἬἩἭἰἴἱἵἸἼἹἽὀὄὁὅὈὌὉὍὐὔὑὕὙὝὠὤὡὥὨὬὩὭ\u1fbf\u1fce\u1ffe\u1fde"},
	{'\u0302', "AÂEÊIÎOÔUÛaâeêiîoôuûCĈcĉGĜgĝHĤhĥJĴjĵSŜsŝWŴwŵYŶyŷZẐzẑẠẬạậẸỆẹệỌỘọộ"},
	{'\u0303', "AÃNÑOÕaãnñoõIĨiĩUŨuũVṼvṽÂẪâẫĂẴăẵEẼeẽÊỄêễÔỖôỗƠỠơỡƯỮưữYỸyỹ"},
	{'\u0304', "AĀaāEĒeēIĪiīOŌoōUŪuūÜǕüǖÄǞäǟȦǠȧǡÆǢæǣǪǬǫǭÖȪöȫÕȬõȭȮȰȯȱYȲyȳИӢиӣУӮуӯGḠgḡḶḸḷḹṚṜṛṝαᾱΑᾹιῑΙῙυῡΥῩ"},
	{'\u0306', "AĂaăEĔeĕGĞgğIĬiĭOŎoŏUŬuŭУЎИЙийуўЖӁжӂАӐаӑЕӖеӗȨḜȩḝẠẶạặαᾰΑᾸιῐΙῘυῠΥῨ"},
	{'\u0307', "CĊcċEĖeėGĠgġIİZŻzżAȦaȧOȮoȯBḂbḃDḊdḋFḞfḟHḢhḣMṀmṁNṄnṅPṖpṗRṘrṙSṠsṡŚṤśṥŠṦšṧṢṨṣṩTṪtṫWẆwẇXẊxẋYẎyẏſẛ"},
	{'\u0308', "AÄEËIÏOÖUÜaäeëiïoöuüyÿYŸΙΪΥΫιϊυϋϒϔЕЁІЇеёіїАӒаӓӘӚәӛЖӜжӝЗӞзӟИӤиӥОӦоӧӨӪөӫЭӬэӭУӰуӱЧӴчӵЫӸыӹHḦhḧÕṎõṏŪṺūṻWẄwẅXẌxẍtẗ"},
	{'\u0309', "AẢaảÂẨâẩĂẲăẳEẺeẻÊỂêểIỈiỉOỎoỏÔỔôổƠỞơởUỦuủƯỬưửYỶyỷ"},
	{'\u030a', "AÅaåUŮuůwẘyẙ"},
	{'\u030b', "OŐoőUŰuűУӲуӳ"},
	{'\u030c', "CČcčDĎdďEĚeěLĽlľNŇnňRŘrřSŠsšTŤtťZŽzžAǍaǎIǏiǐOǑoǒUǓuǔÜǙüǚGǦgǧKǨkǩƷǮʒǯjǰHȞhȟ"},
	{'\u030f', "AȀaȁEȄeȅIȈiȉOȌoȍRȐrȑUȔuȕѴѶѵѷ"},
	{'\u0311', "AȂaȃEȆeȇIȊiȋOȎoȏRȒrȓUȖuȗ"},
	{'\u0313', "αἀΑἈεἐΕἘηἠΗἨιἰΙἸοὀΟὈυὐωὠΩὨρῤ"},
	{'\u0314', "αἁΑἉεἑΕἙηἡΗἩιἱΙἹοὁΟὉυὑΥὙωὡΩὩρῥΡῬ"},
	{'\u031b', "OƠoơUƯuư"},
	{'\u0323', "BḄbḅDḌdḍHḤhḥKḲkḳLḶlḷMṂmṃNṆnṇRṚrṛSṢsṣTṬtṭVṾvṿWẈwẉZẒzẓAẠaạEẸeẹIỊiịOỌoọƠỢơợUỤuụƯỰưựYỴyỵ"},
	{'\u0324', "UṲuṳ"},
	{'\u0325', "AḀaḁ"},
	{'\u0326', "SȘsșTȚtț"},
	{'\u0327', "CÇcçGĢgģKĶkķLĻlļNŅnņRŖrŗSŞsşTŢtţEȨeȩDḐdḑHḨhḩ"},
	{'\u0328', "AĄaąEĘeęIĮiįUŲuųOǪoǫ"},
	{'\u032d', "DḒdḓEḘeḙLḼlḽNṊnṋTṰtṱUṶuṷ"},
	{'\u032e', "HḪhḫ"},
	{'\u0330', "EḚeḛIḬiḭUṴuṵ"},
	{'\u0331', "BḆbḇDḎdḏKḴkḵLḺlḻNṈnṉRṞrṟTṮtṯZẔzẕhẖ"},
	{'\u0338', "\u2190\u219a\u2192\u219b\u2194\u21ae\u21d0\u21cd\u21d4\u21ce\u21d2\u21cf\u2203\u2204\u2208\u2209\u220b\u220c\u2223\u2224\u2225\u2226\u223c\u2241\u2243\u2244\u2245\u2247\u2248\u2249\u003d\u2260\u2261\u2262\u224d\u226d\u003c\u226e\u003e\u226f\u2264\u2270\u2265\u2271\u2272\u2274\u2273\u2275\u2276\u2278\u2277\u2279\u227a\u2280\u227b\u2281\u2282\u2284\u2283\u2285\u2286\u2288\u2287\u2289\u22a2\u22ac\u22a8\u22ad\u22a9\u22ae\u22ab\u22af\u227c\u22e0\u227d\u22e1\u2291\u22e2\u2292\u22e3\u22b2\u22ea\u22b3\u22eb\u22b4\u22ec\u22b5\u22ed"},
	{'\u0342', "ἀἆἁἇἈἎἉἏἠἦἡἧἨἮἩἯἰἶἱἷἸἾἹἿὐὖὑὗὙὟὠὦὡὧὨὮὩὯαᾶ\u00a8\u1fc1ηῆ\u1fbf\u1fcfιῖϊῗ\u1ffe\u1fdfυῦϋῧωῶ"},
	{'\u0345', "ἀᾀἁᾁἂᾂἃᾃἄᾄἅᾅἆᾆἇᾇἈᾈἉᾉἊᾊἋᾋἌᾌἍᾍἎᾎἏᾏἠᾐἡᾑἢᾒἣᾓἤᾔἥᾕἦᾖἧᾗἨᾘἩᾙἪᾚἫᾛἬᾜἭᾝἮᾞἯᾟὠᾠὡᾡὢᾢὣᾣὤᾤὥᾥὦᾦὧᾧὨᾨὩᾩὪᾪὫᾫὬᾬὭᾭὮᾮὯᾯὰᾲαᾳάᾴᾶᾷΑᾼὴῂηῃήῄῆῇΗῌὼῲωῳώῴῶῷΩῼ"},
	{'\u0653', "اآ"},
	{'\u0654', "اأوؤيئەۀہۂےۓ"},
	{'\u0655', "اإ"},
	{'\u093c', "नऩरऱळऴ"},
	{'\u09be', "\u09c7\u09cb"},
	{'\u09d7', "\u09c7\u09cc"},
	{'\u0b3e', "\u0b47\u0b4b"},
	{'\u0b56', "\u0b47\u0b48"},
	{'\u0b57', "\u0b47\u0b4c"},
	{'\u0bbe', "\u0bc6\u0bca\u0bc7\u0bcb"},
	{'\u0bd7', "ஒஔ\u0bc6\u0bcc"},
	{'\u0c56', "\u0c46\u0c48"},
	{'\u0cc2', "\u0cc6\u0cca"},
	{'\u0cd5', "\u0cbf\u0cc0\u0cc6\u0cc7\u0cca\u0ccb"},
	{'\u0cd6', "\u0cc6\u0cc8"},
	{'\u0d3e', "\u0d46\u0d4a\u0d47\u0d4b"},
	{'\u0d57', "\u0d46\u0d4c"},
	{'\u0dca', "\u0dd9\u0dda\u0ddc\u0ddd"},
	{'\u0dcf', "\u0dd9\u0ddc"},
	{'\u0ddf', "\u0dd9\u0dde"},
	{'\u102e', "ဥဦ"},
	{'\u1b35', "ᬅᬆᬇᬈᬉᬊᬋᬌᬍᬎᬑᬒ\u1b3a\u1b3b\u1b3c\u1b3d\u1b3e\u1b40\u1b3f\u1b41\u1b42\u1b43"},
	{'\u3099', "かがきぎくぐけげこごさざしじすずせぜそぞただちぢつづてでとどはばひびふぶへべほぼうゔゝゞカガキギクグケゲコゴサザシジスズセゼソゾタダチヂツヅテデトドハバヒビフブヘベホボウヴワヷヰヸヱヹヲヺヽヾ"},
	{'\u309a', "はぱひぴふぷへぺほぽハパヒピフプヘペホポ"},
	{'\U000110ba', "\U00011099\U0001109a\U0001109b\U0001109c\U000110a5\U000110ab"},
	{'\U00011127', "\U00011131\U0001112e\U00011132\U0001112f"},
	{'\U0001133e', "\U00011347\U0001134b"},
	{'\U00011357', "\U00011347\U0001134c"},
	{'\U000114b0', "\U000114b9\U000114bc"},
	{'\U000114ba', "\U000114b9\U000114bb"},
	{'\U000114bd', "\U000114b9\U000114be"},
	{'\U000115af', "\U000115b8\U000115ba\U000115b9\U000115bb"},
	{'\U00011930', "\U00011935\U00011938"},
}
