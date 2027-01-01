// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// readsItems matches SQL that reads the items table.
var readsItems = regexp.MustCompile(`(?i)\b(FROM|JOIN)\s+items\b`)

// leavesGoneOut is what a query that reads items holds when it leaves the
// gone items out itself: the predicate, or a condition of this package
// that holds it.
var leavesGoneOut = []string{"gone_since", "{needsFetch}", "{needsMatch}", "{searchable}", "{onReview}"}

// readsGone lists, by function or constant, the queries of this package
// that read items without leaving the gone ones out, how many each holds,
// and why that is right. TestWhatReadsItems fails for any other: a new
// query that reads items says "gone_since IS NULL", or is named here with
// its reason, and is called in TestNoReaderSeesAGoneItem.
var readsGone = map[string]struct {
	queries int
	why     string
}{
	"builder.load":         {6, "the build reads the gone items too, with their files, and those of another library whose file moved here: it takes them back"},
	"Reunite":              {2, "through item_files: a gone item plays no file"},
	"Tx.untouched":         {1, "what hangs on the title of a copy, by its id: it plays a file, so it is there"},
	"builder.nameIDs":      {1, "the state of an item the build writes, by id"},
	"builder.override":     {1, "as nameIDs"},
	"builder.otherTitle":   {1, "as nameIDs: an item the build writes, which it may be taking back"},
	"Bound":                {1, "through item_files: a gone item plays no file"},
	"Tx.stillOf":           {1, "a write by id: what was fetched for a title that went meanwhile is kept with it"},
	"forgetImages":         {1, "the downloads for a season or an episode that is gone go too"},
	"builder.noteUnmapped": {1, "as nameIDs"},
	"Tx.splitFrom":         {1, "the title that one was split from, by id, which may have gone since"},
	"Tx.joinSplits":        {2, "the titles that go for good, and what was split from them"},
	"builder.link":         {1, "the record of a file taken from an item of another library, by the file, whether or not that item is there"},
	"SweepGone":            {1, "the sweep reads the gone items, to remove them"},
	"DeleteLibrary":        {2, "a library deleted takes every item with it, and what was split from them"},
	"ListQuery.from":       {1, "the list's FROM; its WHERE, a line below, leaves them out"},
	"runningOf":            {1, "a series' counts and offsets by id, for a write by id"},
	"animeOffsets":         {1, "as runningOf"},
	"SetSeasonCounts":      {1, "a series' counts, written by id: kept while it is gone"},
	"SetItemPrefs":         {1, "the seasons whose choices a series' choice forgets, by id: those of a season that is gone too, which may come back"},
	"holdsItself":          {1, "the choice for a season that is gone counts: it may come back"},
	"Tx.inheritSeasons":    {1, "the seasons of a series that went in this transaction, whose choices another is given"},
	"readShown":            {1, "what a write by id compares with"},
	"SetLocalImage":        {1, "an image on its way is kept: the item may come back"},
	"SetProviderImage":     {1, "as SetLocalImage"},
	"ImportMatches":        {1, "by id, from ItemOfFile and SeriesOfFolder, which leave them out"},
	"foldRows":             {1, "what is kept folded of a gone item is folded again too: it may come back"},
	"DropStale":            {1, "what a provider no longer has goes from a gone item too"},
	"dropProvided":         {1, "as DropStale"},
	"ItemsPlaying":         {1, "through item_files: a gone item plays no file"},
	"DB.libraryItems":      {1, "the scope's join to an item's series; the WHERE leaves them out or reads them alone"},
	"SyncCollections":      {1, "the collections themselves, which are never gone"},
}

// TestWhatReadsItems reads this package's source: every query that reads
// the items table leaves the gone items out (D59), or is listed in
// readsGone with the reason it does not.
func TestWhatReadsItems(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int{}
	where := map[string]string{}
	queries := 0
	for _, pkg := range pkgs {
		for name, file := range pkg.Files {
			for _, decl := range file.Decls {
				var owner string
				switch d := decl.(type) {
				case *ast.FuncDecl:
					owner = d.Name.Name
					if d.Recv != nil && len(d.Recv.List) == 1 {
						recv := d.Recv.List[0].Type
						if star, ok := recv.(*ast.StarExpr); ok {
							recv = star.X
						}
						if id, ok := recv.(*ast.Ident); ok {
							owner = id.Name + "." + owner
						}
					}
					owner = strings.TrimPrefix(owner, "DB.")
					if d.Name.Name == "libraryItems" {
						owner = "DB.libraryItems"
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if v, ok := spec.(*ast.ValueSpec); ok && len(v.Names) > 0 {
							owner = v.Names[0].Name
						}
					}
				}
				for _, text := range sqlOf(decl) {
					// A delete is no reader.
					text = strings.ReplaceAll(text, "DELETE FROM items", "")
					if !readsItems.MatchString(text) {
						continue
					}
					queries++
					guarded := false
					for _, g := range leavesGoneOut {
						guarded = guarded || strings.Contains(text, g)
					}
					if !guarded {
						found[owner]++
						where[owner] = name
					}
				}
			}
		}
	}
	if queries < 80 {
		t.Fatalf("%d queries read items: the source is not read as it was", queries)
	}
	for owner, n := range found {
		if want, ok := readsGone[owner]; !ok || n != want.queries {
			t.Errorf("%s: %s holds %d queries that read items and do not leave the gone ones out, and readsGone names %d",
				where[owner], owner, n, want.queries)
		}
	}
	for owner, want := range readsGone {
		if want.queries != found[owner] {
			t.Errorf("readsGone names %d queries of %s, and it holds %d", want.queries, owner, found[owner])
		}
		if want.queries > 0 && want.why == "" {
			t.Errorf("readsGone gives no reason for %s", owner)
		}
	}
}

// sqlOf is the text of every string a declaration builds: each literal,
// or each chain of literals and names joined with +, a name written as
// {name}.
func sqlOf(decl ast.Node) []string {
	var out []string
	var flat func(e ast.Expr) string
	var walk func(n ast.Node)
	flat = func(e ast.Expr) string {
		switch e := e.(type) {
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				s, _ := strconv.Unquote(e.Value)
				return s
			}
		case *ast.Ident:
			return "{" + e.Name + "}"
		case *ast.ParenExpr:
			return flat(e.X)
		case *ast.BinaryExpr:
			if e.Op == token.ADD {
				return flat(e.X) + flat(e.Y)
			}
		}
		walk(e)
		return "{}"
	}
	walk = func(n ast.Node) {
		ast.Inspect(n, func(n ast.Node) bool {
			switch e := n.(type) {
			case *ast.BinaryExpr:
				if e.Op == token.ADD {
					out = append(out, flat(e))
					return false
				}
			case *ast.BasicLit:
				if e.Kind == token.STRING {
					out = append(out, flat(e))
				}
			}
			return true
		})
	}
	walk(decl)
	return out
}
