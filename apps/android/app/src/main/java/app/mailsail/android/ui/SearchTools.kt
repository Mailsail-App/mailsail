package app.mailsail.android.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import app.mailsail.android.R
import app.mailsail.android.core.Account
import app.mailsail.android.core.AccountModel
import app.mailsail.android.core.Mailbox
import app.mailsail.android.core.SEARCHES
import app.mailsail.android.core.SearchQuery
import app.mailsail.android.core.quietly
import app.mailsail.android.core.recentSearches
import app.mailsail.android.core.setState
import kotlinx.coroutines.launch

/** Conditions to narrow a search with; they are written into the search field. */
@Composable
fun SearchFilters(query: String, onChange: (String) -> Unit) {
    var naming by remember { mutableStateOf(false) }
    var dates by remember { mutableStateOf(false) }
    val from = SearchQuery.value("from", query)
    val after = SearchQuery.value("after", query)
    Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 14.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        FilterChip(
            from != null, { if (from != null) onChange(SearchQuery.setting("from", null, query)) else naming = true },
            { Text(if (from.isNullOrEmpty()) stringResource(R.string.from) else stringResource(R.string.from) + ": " + from, maxLines = 1) }, Modifier.testTag("filterFrom"),
        )
        listOf("has:attachment" to R.string.search_attachment, "is:unread" to R.string.unread, "is:starred" to R.string.search_starred).forEach { (condition, label) ->
            FilterChip(SearchQuery.has(condition, query), { onChange(SearchQuery.toggling(condition, query)) }, { Text(stringResource(label)) }, Modifier.testTag(condition))
        }
        Box {
            val spans = listOf(7L to R.string.search_week, 30L to R.string.search_month, 365L to R.string.search_year)
            val chosen = spans.firstOrNull { (days, _) -> SearchQuery.after(days) == after }?.second
            FilterChip(
                after != null, { dates = true },
                { Text(chosen?.let { stringResource(it) } ?: after ?: stringResource(R.string.search_any_time)) }, Modifier.testTag("filterDate"),
                trailingIcon = { Icon(Icons.Default.ArrowDropDown, null, Modifier.size(18.dp)) },
            )
            DropdownMenu(dates, { dates = false }) {
                DropdownMenuItem({ Text(stringResource(R.string.search_any_time)) }, { dates = false; onChange(SearchQuery.setting("after", null, query)) })
                spans.forEach { (days, label) ->
                    DropdownMenuItem({ Text(stringResource(label)) }, { dates = false; onChange(SearchQuery.setting("after", SearchQuery.after(days), query)) })
                }
            }
        }
    }
    if (naming) {
        var name by remember { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { naming = false },
            title = { Text(stringResource(R.string.from)) },
            text = { OutlinedTextField(name, { name = it }, Modifier.testTag("filterName"), label = { Text(stringResource(R.string.search_name)) }, singleLine = true) },
            confirmButton = { TextButton({ naming = false; onChange(SearchQuery.setting("from", name, query)) }, enabled = name.isNotBlank()) { Text(stringResource(R.string.search_in_mail)) } },
            dismissButton = { TextButton({ naming = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
}

/** The last searches, to run again. */
@Composable
fun RecentSearches(account: Account, onPick: (String) -> Unit) {
    val scope = rememberCoroutineScope()
    var cleared by remember { mutableStateOf(0) }
    val recent by produceState(emptyList<String>(), account, cleared) { quietly { value = recentSearches(account.mail.state(SEARCHES)) } }
    if (recent.isEmpty()) return
    Column(Modifier.fillMaxWidth().padding(top = 4.dp)) {
        Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(stringResource(R.string.search_recent), Modifier.weight(1f), style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            TextButton({ scope.launch { quietly { account.mail.setState(SEARCHES, null) }; cleared++ } }, Modifier.testTag("clearSearches")) { Text(stringResource(R.string.search_clear)) }
        }
        recent.take(5).forEach { q ->
            Row(
                Modifier.fillMaxWidth().clickable { onPick(q) }.padding(horizontal = 20.dp, vertical = 12.dp).testTag("recentSearch"),
                horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.Default.Search, null, Modifier.size(20.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(q, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyLarge)
            }
        }
    }
}

/** Deletes all of Trash or Junk for good, once confirmed. */
@Composable
fun EmptyMailboxButton(account: Account, model: AccountModel, box: Mailbox) {
    var asking by remember { mutableStateOf(false) }
    val emptying by model.emptying.collectAsState()
    val title = stringResource(if (box.role == "junk") R.string.empty_junk else R.string.empty_trash)
    TextButton({ asking = true }, Modifier.testTag("emptyMailbox"), enabled = box.id !in emptying) { Text(title) }
    if (asking) {
        AlertDialog(
            onDismissRequest = { asking = false },
            title = { Text(title) },
            text = { Text(stringResource(R.string.empty_ask)) },
            confirmButton = { TextButton({ asking = false; model.empty(account, box) }, Modifier.testTag("confirmEmpty")) { Text(title, color = MaterialTheme.colorScheme.error) } },
            dismissButton = { TextButton({ asking = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
}
