// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import io.ktor.client.HttpClient
import io.ktor.client.call.save
import io.ktor.client.plugins.HttpTimeout
import io.ktor.client.plugins.timeout
import io.ktor.client.request.*
import io.ktor.client.statement.bodyAsChannel
import io.ktor.client.statement.bodyAsText
import io.ktor.http.*
import io.ktor.utils.io.readAvailable
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.withContext
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.*

sealed class ApiError : Exception() {
    class NoAnswer : ApiError()
    class NotRunnel : ApiError()
    class WrongPassword : ApiError()
    class TooMany(val retryAfterSeconds: Long?) : ApiError()
    class SignedOut : ApiError()
    class AppTooOld(val minimum: String?) : ApiError()
    class ServerTooOld(val revision: Int, val name: String) : ApiError()
    class MissingCall : ApiError()
    class Expired : ApiError()
    class PlaybackOnly : ApiError()
    class InvalidResponse : ApiError()
    class InstanceChanged : ApiError()
    /** No room to convert a video now, why, and who is watching where (04-api.md, section 7.3). */
    class Busy(val reason: String, val holders: List<SlotHolder>, val retryAfterSeconds: Long?) : ApiError()
    /** The server does not make what was asked for, or makes it no higher than [maxHeight]. [reason] is about the video: no other codec helps. */
    class Unsupported(val maxHeight: Int?, val reason: String = "") : ApiError()
    class Http(val status: Int, val detail: String?) : ApiError()
}

@Serializable
private class Failure(val error: Reason, @SerialName("min_client") val minimum: Map<String, String> = emptyMap(),
    val reason: String = "", val holders: List<SlotHolder> = emptyList(), @SerialName("max_h") val maxHeight: Int? = null)

/** Someone whose video is being converted. What they watch is not told. */
@Serializable
data class SlotHolder(val user: String? = null, val device: String? = null, @SerialName("stalled_ms") val stalledMs: Long = 0)

@Serializable
private class Ticket(val ticket: String)

@Serializable
private class Reason(val code: String, val message: String? = null)

@Serializable
private class Libraries(val libraries: List<Library>)

@OptIn(ExperimentalSerializationApi::class)
internal val json = Json {
    exceptionsWithDebugInfo = false
    ignoreUnknownKeys = true
    // Open enums have an explicit OTHER default, including scope (D61, D62).
    coerceInputValues = true
}

/** One client per app. No credentials on probes, redirects or query strings. */
class RunnelClient private constructor(
    private val identity: ClientIdentity,
    private val http: Deferred<HttpClient>,
    /** Where answers are decoded. A screen asks on the thread that draws it. */
    private val decoding: CoroutineDispatcher,
) : AutoCloseable {
    /**
     * Looking for an engine and putting the HTTP client together takes a moment, and the first
     * screen does not need it. It is made on [making], and the first request waits for it.
     */
    constructor(identity: ClientIdentity, making: CoroutineDispatcher = Dispatchers.Default) :
        this(identity, CoroutineScope(making).async {
            HttpClient {
                followRedirects = false
                install(HttpTimeout) { requestTimeoutMillis = 15_000 }
            }
        }, Dispatchers.Default)

    internal constructor(identity: ClientIdentity, http: HttpClient, decoding: CoroutineDispatcher = Dispatchers.Default) :
        this(identity, CompletableDeferred(http), decoding)

    companion object {
        const val REVISION = 38 // internal/api/server.go through home_pick
    }

    private val stopped = MutableStateFlow<ApiError.AppTooOld?>(null)

    @OptIn(ExperimentalCoroutinesApi::class)
    override fun close() {
        http.invokeOnCompletion { failure -> if (failure == null) http.getCompleted().close() }
    }

    suspend fun check(address: String, advertisedId: String? = null): Server {
        val base = serverAddress(address)
        val info = call<ServerInfo>(base, "/server")
        if (info.product != "runnel" || info.instanceId.isBlank() ||
            (advertisedId != null && advertisedId != info.instanceId)
        ) throw ApiError.NotRunnel()
        info.api.minimum[identity.app]?.let { minimum ->
            if (identity.below(minimum)) throw ApiError.AppTooOld(minimum).also { stopped.value = it }
        }
        if (info.api.version != 1 || info.api.revision < REVISION) {
            throw ApiError.ServerTooOld(info.api.revision, info.name)
        }
        return Server(base, info)
    }

    internal suspend fun login(server: Server, device: Device, name: String, password: String): SignIn {
        server.requireFeature("token_scope")
        return call(server.address, "/auth/login", body = buildJsonObject {
            put("name", name)
            put("password", password)
            put("device", json.encodeToJsonElement(device))
        })
    }

    internal fun device(id: String, name: String) = Device(id, name, identity.client)

    internal suspend fun start(server: Server, device: Device): Pairing {
        server.requireFeature("pairing")
        server.requireFeature("token_scope")
        val ticket = call<Code>(server.address, "/auth/pair/start", body = buildJsonObject {
            put("device", json.encodeToJsonElement(device))
        })
        if (!ticket.code.matches(Regex("[A-Za-z0-9]{6}")) || ticket.expiresInMs <= 0 ||
            ticket.pollEveryMs <= 0 || ticket.secret.isBlank()
        ) throw ApiError.InvalidResponse()
        return Pairing(server, ticket)
    }

    /** A waiting poll (202) has no token yet. Only the originating server gets the secret. */
    internal suspend fun poll(pairing: Pairing): SignIn? {
        val response = request(pairing.server.address, "/auth/pair/poll", body = buildJsonObject {
            put("code", pairing.code)
            put("secret", pairing.ticket.secret)
        })
        return if (response.status == 202) null else response.decode()
    }

    internal suspend fun me(server: Server, token: String): Account =
        call(server.address, "/auth/me", token)

    internal suspend fun libraries(server: Server, token: String): List<Library> =
        call<Libraries>(server.address, "/libraries", token).libraries

    /**
     * One page of the person's change feed (04-api.md, section 5), checked before a copy
     * rests on it: the page names an instance and an epoch, and unless it asks for a reset
     * it answers the `since` that was asked, moves to an `upto` no further than `latest`.
     * The token travels in the header, never in a query string or an error.
     */
    internal suspend fun changes(
        server: Server,
        token: String,
        since: Long,
        epoch: String? = null,
        limit: Int = 500,
    ): ChangesPage {
        server.requireFeature("changes")
        server.requireFeature("epoch")
        require(limit in 1..2000) { "limit must be 1 to 2000" }
        val reply = request(server.address, "/changes", token, query = {
            parameters.append("since", since.toString())
            parameters.append("limit", limit.toString())
            // The epoch goes with every sequence above zero, and only then (5).
            if (since > 0L && !epoch.isNullOrEmpty()) parameters.append("epoch", epoch)
        })
        return decodeChangesPage(reply.text, expectedSince = since)
    }

    internal suspend fun homePicks(server: Server, token: String): List<Long> {
        server.requireFeature("home_pick")
        val ids = mutableListOf<Long>()
        var day: String? = null
        var count: Int? = null
        for (skip in 0 until HOME_PICKS) {
            val answer = call<PickAnswer>(server.address, "/home/pick", token, query = {
                parameters.append("skip", skip.toString())
            })
            if (answer.count < 0 || answer.day.isBlank() ||
                (day != null && (day != answer.day || count != answer.count))) throw ApiError.InvalidResponse()
            day = answer.day
            count = answer.count
            if (count == 0) {
                if (answer.pick != null) throw ApiError.InvalidResponse()
                break
            }
            val id = answer.pick?.item?.id ?: throw ApiError.InvalidResponse()
            if (id in ids) throw ApiError.InvalidResponse()
            ids.add(id)
            if (ids.size >= count) break
        }
        return ids
    }

    /** The answer as it came, so a later version of the app can read more of what was kept. */
    internal suspend fun detail(server: Server, token: String, id: Long): Pair<ItemDetail, String> {
        val reply = request(server.address, "/items/$id", token)
        val detail = reply.decode<ItemDetail>()
        if (detail.id != id) throw ApiError.InvalidResponse()
        return detail to reply.text
    }

    /** The ids of what matches, in the server's order. */
    internal suspend fun search(server: Server, token: String, text: String): List<Long> =
        call<TitlesAnswer>(server.address, "/search", token, query = {
            parameters.append("q", text)
            parameters.append("limit", SEARCH_LIMIT.toString())
        }).items.map { it.id }

    internal suspend fun person(server: Server, token: String, id: Long): KeptPerson {
        server.requireFeature("credits")
        val person = call<PersonAnswer>(server.address, "/people/$id", token)
        if (person.id != id) throw ApiError.InvalidResponse()
        // The server's own order, which is the newest first.
        val titles = call<TitlesAnswer>(server.address, "/items", token, query = {
            parameters.append("person", id.toString())
            parameters.append("limit", "1000")
        })
        return KeptPerson(id, person.name, person.department, person.image,
            titles.items.map { KeptTitle(it.id, it.credit?.role.orEmpty(), it.credit?.episodes) })
    }

    internal suspend fun change(server: Server, token: String, id: Long, change: ItemChange, value: Boolean) {
        val action = when (change) {
            ItemChange.LIST -> { server.requireFeature("list"); "list" }
            ItemChange.PLAYED -> "played"
        }
        val method = if (value) HttpMethod.Put else HttpMethod.Delete
        val reply = request(server.address, "/items/$id/$action", token, method = method)
        if (reply.status != 204) throw ApiError.InvalidResponse()
    }

    internal suspend fun prefs(server: Server, token: String): TrackPrefs =
        call<PrefsAnswer>(server.address, "/auth/me/prefs", token).defaults

    /** Replaces the whole choice. What a track looked like goes with the language it belonged to (7.8). */
    internal suspend fun setPrefs(server: Server, token: String, prefs: TrackPrefs) {
        val reply = request(server.address, "/auth/me/prefs", token,
            body = json.encodeToJsonElement(prefs).jsonObject, method = HttpMethod.Put)
        if (reply.status != 204) throw ApiError.InvalidResponse()
    }

    internal suspend fun setPrefs(server: Server, token: String, id: Long, prefs: TrackPrefs) {
        val reply = request(server.address, "/items/$id/prefs", token,
            body = json.encodeToJsonElement(prefs).jsonObject, method = HttpMethod.Put)
        if (reply.status != 204) throw ApiError.InvalidResponse()
    }

    internal suspend fun progress(server: Server, token: String, report: ProgressReport) {
        request(server.address, "/progress", token, body = json.encodeToJsonElement(report).jsonObject)
    }

    internal suspend fun file(server: Server, token: String, id: Long): MediaFile =
        call(server.address, "/files/$id", token)

    /** An address under the API for a player that fetches by itself, with the headers a request here has. */
    internal fun media(server: Server, token: String, path: String, query: List<Pair<String, String>> = emptyList()) = MediaSource(
        "${server.address}/api/v1$path" + if (query.isEmpty()) "" else "?" + query.formUrlEncode(),
        mapOf("X-Runnel-Client" to identity.header, HttpHeaders.Authorization to "Bearer $token"))

    /**
     * Has the server get a file ready. The answer is a ticket for a stream that waits, or null for
     * a file that plays as it is. It comes once the encoder's first output has.
     */
    internal suspend fun prepare(server: Server, token: String, file: Long, body: JsonObject): String? {
        val reply = request(server.address, "/files/$file/prepare", token, body = body, timeoutMs = 45_000)
        return if (reply.status == 204) null else reply.decode<Ticket>().ticket
    }

    /** One of a file's attachments, handed on in pieces as it comes. */
    internal suspend fun attachment(server: Server, token: String, file: MediaFile, idx: Int, write: (ByteArray, Int) -> Unit) {
        request(server.address, "/files/${file.id}/attachments/$idx", token, timeoutMs = 120_000, into = write, query = {
            parameters.append("fp", file.fingerprint.orEmpty())
        })
    }

    /** The device that shows [code], or [ApiError.Expired] when none waits with it any more. */
    internal suspend fun waiting(server: Server, token: String, code: String): WaitingDevice {
        server.requireFeature("pairing")
        val waiting = call<WaitingCode>(server.address, "/auth/pair/${code.pairingCode()}", token)
        return WaitingDevice(waiting.code, waiting.device.name, waiting.device.client)
    }

    /** Lets the device in to browse and play. [userId] is for an admin who lets it in as someone else. */
    internal suspend fun approve(server: Server, token: String, code: String, userId: Long?) {
        val reply = request(server.address, "/auth/pair/approve", token, body = buildJsonObject {
            put("code", code.pairingCode())
            if (userId != null) put("user_id", userId)
        })
        if (reply.status != 204) throw ApiError.InvalidResponse()
    }

    internal suspend fun users(server: Server, token: String): List<User> =
        call<Users>(server.address, "/admin/users", token).users

    // It goes into a path. The server takes nothing else either.
    private fun String.pairingCode() = also { require(it.matches(Regex("[A-Za-z0-9]{6}"))) { "Not a pairing code" } }

    internal suspend fun logout(server: Server, token: String) {
        if (request(server.address, "/auth/logout", token, method = HttpMethod.Post).status != 204) {
            throw ApiError.InvalidResponse()
        }
    }

    private fun Server.requireFeature(feature: String) {
        if (feature !in info.api.features) throw ApiError.MissingCall()
    }

    private class Reply(val status: Int, val text: String)

    private suspend inline fun <reified T> Reply.decode(): T = withContext(decoding) {
        try {
            json.decodeFromString<T>(text)
        } catch (_: SerializationException) {
            throw ApiError.InvalidResponse()
        }
    }

    private suspend inline fun <reified T> call(
        base: String, path: String, token: String? = null, body: JsonObject? = null,
        noinline query: URLBuilder.() -> Unit = {},
    ): T {
        val reply = request(base, path, token, body, query = query)
        if (path == "/server" && reply.text.trimStart().startsWith("<")) throw ApiError.NotRunnel()
        return reply.decode<T>()
    }

    private suspend fun request(
        base: String, path: String, token: String? = null, body: JsonObject? = null,
        method: HttpMethod = if (body != null) HttpMethod.Post else HttpMethod.Get,
        timeoutMs: Long? = null, into: ((ByteArray, Int) -> Unit)? = null,
        query: URLBuilder.() -> Unit = {},
    ): Reply {
        val http = http.await()
        stopped.value?.let { throw it }
        val request: HttpRequestBuilder.() -> Unit = {
            url("$base/api/v1$path")
            this.method = method
            if (timeoutMs != null) timeout { requestTimeoutMillis = timeoutMs }
            header("X-Runnel-Client", identity.header)
            if (token != null) bearerAuth(token)
            if (body != null) {
                contentType(ContentType.Application.Json)
                setBody(body.toString())
            }
            url(query)
        }
        val response = try {
            if (into == null) http.request(request) else http.prepareRequest(request).execute { response ->
                if (response.status.isSuccess()) {
                    val channel = response.bodyAsChannel()
                    val buffer = ByteArray(64 * 1024)
                    while (true) {
                        val read = channel.readAvailable(buffer)
                        if (read < 0) break
                        into(buffer, read)
                    }
                    null
                } else response.call.save().response
            } ?: return Reply(200, "")
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            currentCoroutineContext().ensureActive()
            throw ApiError.NoAnswer()
        }
        val status = response.status.value
        // Reading the body also parses untrusted headers such as Content-Type and charset.
        val text = try {
            response.bodyAsText()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            currentCoroutineContext().ensureActive()
            if (response.status.isSuccess()) throw ApiError.InvalidResponse()
            // Error details are optional. The status still determines revocation and retry.
            ""
        }
        if (response.status.isSuccess()) return Reply(status, text)
        val failure = try {
            json.decodeFromString<Failure>(text)
        } catch (_: SerializationException) {
            null // A proxy may have answered. The status still matters.
        }
        val code = failure?.error?.code
        throw when {
            status == 400 && code == "client_too_old" ->
                ApiError.AppTooOld(failure.minimum[identity.app]).also { stopped.value = it }
            status == 404 && code == "no_route" -> ApiError.MissingCall()
            status == 401 && token != null -> ApiError.SignedOut()
            status == 401 && path == "/auth/login" -> ApiError.WrongPassword()
            status == 429 -> ApiError.TooMany(response.headers[HttpHeaders.RetryAfter]?.toLongOrNull())
            status == 403 && code == "playback_only" -> ApiError.PlaybackOnly()
            status == 503 && code == "busy" -> ApiError.Busy(failure.reason, failure.holders,
                response.headers[HttpHeaders.RetryAfter]?.toLongOrNull())
            status == 409 && code == "unsupported" -> ApiError.Unsupported(failure.maxHeight, failure.reason)
            path.startsWith("/auth/pair/") && (status == 410 || (status == 404 && code == "not_found")) ->
                ApiError.Expired()
            path == "/server" && status < 500 && failure == null -> ApiError.NotRunnel()
            else -> ApiError.Http(status, failure?.error?.message)
        }
    }
}

/** Bare hosts use Runnel's port. Explicit HTTP(S) URLs keep their proxy path and port. */
internal fun serverAddress(input: String): String {
    val address = input.trim()
    val bare = "://" !in address
    val authority = address.substringAfter("://").substringBefore('/')
    if (authority.isEmpty() || '@' in authority ||
        address.any { it.isWhitespace() || it.isISOControl() || it in "?#\\" } ||
        (bare && '/' in address.trimEnd('/')) ||
        (!bare && address.substringBefore("://").lowercase() !in setOf("http", "https"))
    ) throw ApiError.NotRunnel()

    // Ktor can supply localhost for a missing host and treats port zero as unspecified.
    // Check the authority as typed, before either default can be applied.
    val host = when {
        authority.startsWith('[') -> {
            val literal = authority.substringAfter('[').substringBefore(']')
            if (']' !in authority || !isIpv6(literal)) throw ApiError.NotRunnel()
            "[$literal]"
        }
        bare && authority.count { it == ':' } > 1 -> {
            if (!isIpv6(authority)) throw ApiError.NotRunnel()
            return "http://[$authority]:8610"
        }
        else -> authority.substringBefore(':').also {
            if (it.isEmpty() || '[' in it || ']' in it) throw ApiError.NotRunnel()
        }
    }
    val suffix = authority.removePrefix(host)
    if (suffix.isNotEmpty()) {
        val port = suffix.drop(1)
        if (!suffix.startsWith(':') || port.any { it !in '0'..'9' } || port.toIntOrNull() !in 1..65535) {
            throw ApiError.NotRunnel()
        }
    }
    val url = try {
        Url(if (bare) "http://$authority" else address)
    } catch (_: Exception) {
        throw ApiError.NotRunnel()
    }
    val port = if (bare && suffix.isEmpty()) ":8610" else suffix
    return "${url.protocol.name}://$host$port" + url.encodedPath.trimEnd('/')
}

private fun isIpv6(literal: String): Boolean {
    val halves = literal.split("::")
    if (halves.size > 2) return false
    val groups = halves.filter { it.isNotEmpty() }.flatMap { it.split(':') }
    var count = 0
    for ((index, group) in groups.withIndex()) {
        if ('.' in group && index == groups.lastIndex && literal.endsWith(group)) {
            val octets = group.split('.')
            if (octets.size != 4 || octets.any { it.toIntOrNull() !in 0..255 || it.any { c -> c !in '0'..'9' } }) {
                return false
            }
            count += 2
        } else {
            if (group.length !in 1..4 || group.any { it !in "0123456789abcdefABCDEF" }) return false
            count++
        }
    }
    return if (halves.size == 2) count < 8 else count == 8
}
