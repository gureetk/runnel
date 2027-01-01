// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Text
import ca.gureet.runnel.core.*

/** Someone's titles here. The card they were opened from gives the name and the photo at once. */
@Composable
internal fun PersonScreen(home: Home, credit: Credit, page: PersonPage?, asked: Boolean, place: DetailPlace,
    details: Details, open: (HomeCard) -> Unit, change: (PageChange) -> Unit) {
    val c = LocalColors.current
    val actions = rememberCardActions(home, details, change)
    Box(Modifier.fillMaxSize().padding(top = 21.dp)) {
        Photo(home, page?.image ?: credit.image, Modifier.size(180.dp, 240.dp))
        Column(Modifier.padding(start = 212.dp)) {
            Text(page?.name ?: credit.name, color = c.ink, style = TvType.displayLarge, maxLines = 1,
                overflow = TextOverflow.Ellipsis)
            val count = page?.titles?.size?.let { pluralStringResource(R.plurals.title_count, it, it) }
            Text(listOfNotNull(page?.department?.ifEmpty { null }, count).joinToString(" · "),
                Modifier.padding(top = 8.dp).height(56.dp), color = c.muted, style = TvType.bodyLarge)
            if (page != null) {
                CardRow(stringResource(R.string.in_library), page.titles, { _, it -> it.item.card.id.toString() }, true,
                    place.film, { place.film = it }) { _, title, modifier ->
                    val episodes = title.episodes?.takeIf { it > 0 }?.let { pluralStringResource(R.plurals.episode_count, it, it) }
                    HomeTile(home, title.item, HomeRow.Recent, modifier, { actions.menu = title.item },
                        listOfNotNull(title.role.ifEmpty { null }, episodes).joinToString(" · ")) { open(title.item) }
                }
            } else if (asked) Text(stringResource(R.string.person_away), color = c.ink, style = TvType.bodyLarge)
        }
    }
    CardPanels(actions)
}
