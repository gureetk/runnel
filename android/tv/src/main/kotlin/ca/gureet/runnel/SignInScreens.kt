// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.*
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Icon
import androidx.tv.material3.Text
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.scale
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.withStyle
import com.google.zxing.BarcodeFormat
import com.google.zxing.WriterException
import com.google.zxing.qrcode.QRCodeWriter

@Composable
internal fun Brand(compact: Boolean = false) {
    val colors = LocalColors.current
    Row(horizontalArrangement = Arrangement.spacedBy(7.dp)) {
        Box(Modifier.size(32.dp).background(Color(0xff0b3b48), ControlShape)) {
            Image(painterResource(R.drawable.ic_launcher_foreground), stringResource(R.string.app_name),
                Modifier.fillMaxSize().scale(1.55f))
        }
        if (!compact) Icon(painterResource(R.drawable.wordmark), null, tint = colors.ink)
    }
}

@Composable
internal fun Qr(address: String, modifier: Modifier) {
    val matrix = remember(address) {
        try {
            QRCodeWriter().encode(address, BarcodeFormat.QR_CODE, 0, 0)
        } catch (_: WriterException) {
            null // The printed address still works for a URL beyond QR capacity.
        }
    } ?: return
    Canvas(modifier.background(Color.White)) {
        val cell = (size.minDimension / matrix.width).toInt().toFloat()
        val start = (size.minDimension - cell * matrix.width) / 2
        for (y in 0 until matrix.height) for (x in 0 until matrix.width) {
            if (matrix[x, y]) drawRect(Color(0xff0b2b34), Offset(start + x * cell, start + y * cell), Size(cell, cell))
        }
    }
}

@Composable
internal fun Headline(text: String) {
    Text(text, style = TvType.headlineLarge, color = LocalColors.current.ink, maxLines = 1,
        overflow = TextOverflow.Ellipsis)
}

@Composable
internal fun Note(text: String, modifier: Modifier = Modifier) {
    Text(text, modifier, color = LocalColors.current.muted, style = TvType.bodyLarge)
}

internal data class Destination(val name: String, val address: String, val version: String, val id: String)
internal data class Found(val name: String, val server: Destination? = null)

@Composable
internal fun ChooseServer(
    servers: List<Found>, permission: Boolean, timedOut: Boolean, focusAddress: Boolean, search: Int,
    connect: (Destination) -> Unit, type: () -> Unit, settings: () -> Unit,
) {
    val first = remember { FocusRequester() }
    val address = remember { FocusRequester() }
    val available = servers.firstOrNull { it.server != null }
    // Android gives the focus to the only item there is before a server is found. That is not a choice.
    var settled by remember(search) { mutableStateOf(false) }
    LaunchedEffect(available, focusAddress, permission, search) {
        if (!settled && (available != null || !permission || focusAddress)) {
            (if (available != null) first else address).requestFocus()
            settled = true
        }
    }
    val c = LocalColors.current
    Column(Modifier.width(480.dp)) {
        Brand()
        Spacer(Modifier.height(40.dp))
        Headline(stringResource(R.string.choose))
        Spacer(Modifier.height(12.dp))
        Note(stringResource(R.string.found))
        Spacer(Modifier.height(20.dp))
        Column(
            Modifier.weight(1f, fill = false)
                .onPreviewKeyEvent { if (it.type == KeyEventType.KeyDown) settled = true; false }
                .focusGroup().verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            servers.forEach { item ->
                key(item.server?.id ?: item.name) {
                    val server = item.server
                    val detail = if (server == null) stringResource(R.string.update_server, item.name)
                        else stringResource(R.string.server_detail, server.address.removePrefix("http://"), server.version)
                    TvListItem(item.name, R.drawable.ic_server,
                        if (item == available) Modifier.focusRequester(first) else Modifier,
                        detail = detail, enabled = server != null,
                    ) { server?.let(connect) }
                }
            }
            TvListItem(stringResource(R.string.type_address), R.drawable.ic_keyboard,
                modifier = Modifier.focusRequester(address), onClick = type)
        }
        if (permission) Row(Modifier.padding(top = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            val none = timedOut && servers.isEmpty()
            if (!none) ProgressRing(0.7f)
            Text(stringResource(if (none) R.string.none_found else R.string.looking),
                color = c.muted, style = TvType.bodyMedium)
        }
    }
    Column(Modifier.offset(564.dp, 102.dp).width(300.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Note(stringResource(if (permission) R.string.not_listed else R.string.permission_help))
        if (!permission) TvButton(stringResource(R.string.permission_settings), kind = ButtonKind.Tonal, onClick = settings)
    }
}

@Composable
internal fun Address(initial: String, submit: (String) -> Unit) {
    val input = rememberTextFieldState(initial)
    val first = remember { FocusRequester() }
    val connect = { submit(input.text.toString().trim()) }
    Column(Modifier.width(440.dp), verticalArrangement = Arrangement.spacedBy(24.dp)) {
        Brand()
        Headline(stringResource(R.string.type_address))
        TvField(stringResource(R.string.server_address), input, Modifier.focusRequester(first),
            placeholder = stringResource(R.string.example_address), onDone = connect)
        TvButton(stringResource(R.string.connect), onClick = connect)
    }
    Note(stringResource(R.string.address_help), Modifier.offset(552.dp, 140.dp).width(312.dp))
    LaunchedEffect(Unit) { first.requestFocus() }
}

@Composable
private fun CodeBoxes(code: String, expired: Boolean) {
    val c = LocalColors.current
    val label = stringResource(R.string.pair_code, code.toList().joinToString(" "))
    Row(Modifier.clearAndSetSemantics { contentDescription = label }.alpha(if (expired) 0.38f else 1f),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        for (letter in code) Box(Modifier.size(56.dp, 72.dp).background(c.surface3, ControlShape),
            contentAlignment = Alignment.Center,
        ) {
            Text(letter.toString(), style = TvType.displayLarge.tabular.copy(fontWeight = FontWeight.SemiBold),
                color = c.ink)
        }
    }
}

internal data class CodeDisplay(val code: String, val left: String?, val approved: String? = null)

@Composable
internal fun PairScreen(
    server: Destination, adding: Boolean, display: CodeDisplay?,
    password: () -> Unit, another: () -> Unit, renew: () -> Unit,
) {
    val c = LocalColors.current
    val first = remember { FocusRequester() }
    val expired = display != null && display.left == null
    val approved = display?.approved
    val address = server.address + "/pair"
    Column(Modifier.width(592.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        Brand()
        Box(Modifier.padding(top = 20.dp)) {
            Headline(if (adding) stringResource(R.string.add_title) else stringResource(R.string.sign_in_to, server.name))
        }
        if (approved != null) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Icon(painterResource(R.drawable.ic_check), null, tint = c.primary)
                Text(stringResource(R.string.approved, approved), color = c.ink, style = TvType.titleLarge)
            }
            return@Column
        }
        Text(buildAnnotatedString {
            append(stringResource(R.string.pair_first) + " ")
            withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { append(address.removePrefix("http://")) }
        }, Modifier.width(520.dp), style = TvType.bodyLarge, color = c.ink, maxLines = 3, overflow = TextOverflow.Ellipsis)
        Text(stringResource(R.string.pair_second), color = c.ink, style = TvType.bodyLarge)
        if (display != null) CodeBoxes(display.code, expired) else Spacer(Modifier.height(72.dp))
        val label = when {
            display == null -> stringResource(R.string.wait)
            expired -> stringResource(R.string.expired)
            else -> stringResource(R.string.waiting, display.left.orEmpty())
        }
        Text(label, color = c.muted, style = TvType.bodyMedium.tabular)
        if (expired) TvButton(stringResource(R.string.new_code), Modifier.focusRequester(first), onClick = renew)
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            TvButton(stringResource(R.string.use_password), if (!expired) Modifier.focusRequester(first) else Modifier,
                ButtonKind.Tonal, onClick = password)
            TvButton(stringResource(R.string.other_server), kind = ButtonKind.Text, onClick = another)
        }
    }
    if (display != null && approved == null && !expired) {
        Qr("$address?code=${display.code}", Modifier.offset(632.dp, 102.dp).size(200.dp))
    }
    LaunchedEffect(expired, approved) { if (approved == null) first.requestFocus() }
}

@Composable
internal fun PasswordScreen(
    server: String, busy: Boolean, error: Int?, attempt: Int,
    login: (String, String) -> Unit, pairing: () -> Unit,
) {
    val first = remember { FocusRequester() }
    val secret = remember { FocusRequester() }
    val name = rememberTextFieldState()
    // Never save the password in an Activity state bundle.
    val password = remember { TextFieldState() }
    val submit = { if (!busy) login(name.text.toString(), password.text.toString()) }
    Column(Modifier.width(440.dp), verticalArrangement = Arrangement.spacedBy(20.dp)) {
        Brand()
        Box(Modifier.padding(top = 20.dp)) { Headline(stringResource(R.string.sign_in_to, server)) }
        TvField(stringResource(R.string.name), name, Modifier.focusRequester(first))
        TvField(stringResource(R.string.password), password, Modifier.focusRequester(secret),
            password = true, error = error?.let { stringResource(it) }, onDone = submit)
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            TvButton(stringResource(if (busy) R.string.signing_in else R.string.sign_in), onClick = submit)
            TvButton(stringResource(R.string.use_code), kind = ButtonKind.Tonal, onClick = pairing)
        }
    }
    Note(stringResource(R.string.keyboard_help), Modifier.offset(552.dp, 192.dp).width(310.dp))
    LaunchedEffect(attempt) { if (error != null) secret.requestFocus() else first.requestFocus() }
}
