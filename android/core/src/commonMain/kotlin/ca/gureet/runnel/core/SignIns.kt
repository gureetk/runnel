// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonObject
import kotlin.concurrent.Volatile
import kotlin.uuid.Uuid

/** Implementations encrypt at rest and do file and key operations off the UI thread. */
interface SignInStorage {
    /** Null means absent or conclusively unusable. Throw for failures worth retrying. */
    suspend fun read(): ByteArray?
    suspend fun replace(bytes: ByteArray)
}

class SignInStorageUnavailable : Exception("Could not open saved sign-ins")

/** A spent code. Keep its token private until the caller accepts the result of the timed poll. */
class Approval internal constructor(private val save: suspend () -> Person) {
    suspend fun accept(): Person = save()
}

enum class SignOut { REVOKED, LOCAL_ONLY }

data class SavedServer(
    val address: String,
    val instanceId: String,
    val people: List<Person>,
    /** What the server called itself at the last check, for a cold launch with no connection. */
    val serverName: String? = null,
    val serverVersion: String? = null,
)

/** Who takes a person's copy away when sign-ins drop them (5). [LibrarySync] is that, so an
 * open copy closes before its files go; without one, the store deletes the files directly. */
internal interface CopyCleanup {
    suspend fun remove(userId: Long, expectedGeneration: Long? = null)
    suspend fun removeAll()
}

@Serializable
private class Saved(
    val deviceId: String,
    val address: String? = null,
    val instanceId: String? = null,
    val accounts: List<SignIn> = emptyList(),
    val lastUserId: Long? = null,
    val serverName: String? = null,
    val serverVersion: String? = null,
    val pendingDeletes: Set<Long> = emptySet(),
)

/** One per installation. A saved address must be checked again before its tokens can be used. */
class SignIns private constructor(
    private val client: RunnelClient,
    private val storage: SignInStorage,
    private val device: Device,
    private var saved: Saved,
    copies: LocalCopyStore?,
) {
    companion object {
        suspend fun open(
            client: RunnelClient,
            storage: SignInStorage,
            deviceName: String,
            copies: LocalCopyStore? = null,
        ): SignIns = try {
            val saved = storage.read()?.let { decode(it) } ?: Saved(Uuid.random().toString()).also {
                storage.replace(json.encodeToString(it).encodeToByteArray())
            }
            SignIns(client, storage, client.device(saved.deviceId, shortName(deviceName)), saved, copies)
        } catch (_: CancellationException) {
            throw CancellationException("Opening sign-ins was cancelled")
        } catch (_: Exception) {
            // Storage errors can quote the input, including in a nested cause.
            throw SignInStorageUnavailable()
        }

        private fun decode(bytes: ByteArray): Saved? = try {
            json.decodeFromString<Saved>(bytes.decodeToString(throwOnInvalidSequence = true))
        } catch (_: CharacterCodingException) {
            null
        } catch (_: SerializationException) {
            null
        }

        // The server counts UTF-8 bytes. Cut before a partial code point.
        private fun shortName(name: String): String {
            val bytes = name.encodeToByteArray()
            if (bytes.size <= 100) return name
            var end = 100
            while (bytes[end].toInt() and 0xc0 == 0x80) end--
            return bytes.decodeToString(endIndex = end)
        }
    }

    private val lock = Mutex()
    private var connected: Server? = null
    private val connecting = Mutex()
    private val userGenerations = HashMap<Long, Long>()

    private inner class DirectCleanup(private val store: LocalCopyStore) : CopyCleanup {
        override suspend fun remove(userId: Long, expectedGeneration: Long?) {
            if (expectedGeneration != null && userGeneration(userId) != expectedGeneration) return
            val removed = try {
                store.remove(userId)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                false
            }
            if (removed) {
                try {
                    clearPendingDelete(userId)
                } catch (_: SignInStorageUnavailable) {
                }
            }
        }

        override suspend fun removeAll() {
            val pending = pendingDeletes()
            val removed = try {
                store.removeAll()
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                false
            }
            if (removed && pending.isNotEmpty()) {
                try {
                    clearPendingDeletes(pending)
                } catch (_: SignInStorageUnavailable) {
                }
            }
        }
    }

    // Set once while the installation is built; read under the paths that drop copies.
    @Volatile
    private var cleanup: CopyCleanup? = copies?.let { DirectCleanup(it) }

    /** The sync engine takes the copies over: it closes what it holds before the files go (5). */
    internal fun coordinate(cleanup: CopyCleanup) {
        this.cleanup = cleanup
    }

    suspend fun read(): SavedServer? = lock.withLock {
        val current = saved
        SavedServer(current.address ?: return null, current.instanceId ?: return null,
            current.accounts.map { it.person }, current.serverName, current.serverVersion)
    }

    /** Currently verified server connection, or null when offline or invalidated. */
    suspend fun connectedServer(): Server? = lock.withLock { connected }

    internal suspend fun hasAccount(userId: Long): Boolean = lock.withLock {
        saved.accounts.any { it.user.id == userId }
    }

    internal suspend fun userGeneration(userId: Long): Long = lock.withLock {
        userGenerations[userId] ?: 0L
    }

    internal suspend fun pendingDeletes(): Set<Long> = lock.withLock { saved.pendingDeletes }

    internal suspend fun isPendingDelete(userId: Long): Boolean = lock.withLock {
        userId in saved.pendingDeletes
    }

    internal suspend fun markPendingDelete(userId: Long) {
        lock.withLock {
            if (userId !in saved.pendingDeletes) {
                save(saved.accounts, pendingDeletes = saved.pendingDeletes + userId)
            }
        }
    }

    internal suspend fun clearPendingDelete(userId: Long) {
        lock.withLock {
            if (userId in saved.pendingDeletes) {
                save(saved.accounts, pendingDeletes = saved.pendingDeletes - userId)
            }
        }
    }

    internal suspend fun clearPendingDeletes(userIds: Set<Long>) {
        lock.withLock {
            val remaining = saved.pendingDeletes - userIds
            if (remaining.size != saved.pendingDeletes.size) {
                save(saved.accounts, pendingDeletes = remaining)
            }
        }
    }

    /** Clears the active connection if it still belongs to [instanceId], so stale credentials cannot be reused. */
    internal suspend fun invalidateConnection(instanceId: String) {
        lock.withLock {
            if (connected?.info?.instanceId == instanceId) connected = null
        }
    }

    val deviceName get() = device.name

    suspend fun lastUserId(): Long? = lock.withLock { saved.lastUserId }

    /** Drop the destination too, so a restart cannot reconnect to a server we left. */
    suspend fun disconnect() = connecting.withLock {
        lock.withLock {
            val removed = saved.accounts
            val pending = saved.pendingDeletes + removed.map { it.user.id }
            save(emptyList(), null, null, null, null, pendingDeletes = pending)
            bumpGenerations(removed)
            connected = null
        }
        withContext(NonCancellable) { cleanup?.removeAll() }
    }

    suspend fun connect(address: String, advertisedId: String? = null): Server = connecting.withLock {
        // A failed recheck must not leave the previous connection usable.
        val before = lock.withLock { connected.also { connected = null } }
        var dropCopies = false
        val server = try {
            val server = client.check(address, advertisedId)
            lock.withLock {
                if (server.address != saved.address || server.info.instanceId != saved.instanceId ||
                    server.info.name != saved.serverName || server.info.version != saved.serverVersion
                ) {
                    val sameInstance = server.info.instanceId == saved.instanceId
                    val removed = if (sameInstance) emptyList() else saved.accounts
                    val accounts = if (sameInstance) saved.accounts else emptyList()
                    // A copy belongs to one instance and its people: another instance leaves nothing.
                    dropCopies = !sameInstance && saved.instanceId != null
                    val pending = if (dropCopies) {
                        saved.pendingDeletes + removed.map { it.user.id }
                    } else {
                        saved.pendingDeletes
                    }
                    save(
                        accounts,
                        server.address,
                        server.info.instanceId,
                        server.info.name,
                        server.info.version,
                        pendingDeletes = pending,
                    )
                    if (!sameInstance) bumpGenerations(removed)
                }
                connected = if (dropCopies) null else server
            }
            server
        } catch (e: CancellationException) {
            // A check that was given up says nothing of the server. What else is under way goes on.
            if (!dropCopies) withContext(NonCancellable) { lock.withLock { connected = connected ?: before } }
            throw e
        }
        if (dropCopies) {
            withContext(NonCancellable) { cleanup?.removeAll() }
            currentCoroutineContext().ensureActive()
            lock.withLock { connected = server }
        }
        server
    }

    suspend fun login(name: String, password: String): Person {
        val server = server()
        return remember(server, client.login(server, device, name, password))
    }

    suspend fun startPairing(): Pairing = client.start(server(), device)

    suspend fun poll(pairing: Pairing): Approval? {
        val server = server()
        if (pairing.server !== server) throw ApiError.Expired()
        val account = client.poll(pairing) ?: return null
        return Approval { remember(server, account) }
    }

    /** Check the chosen person's token and refresh their name, scope and admin flag. */
    suspend fun select(userId: Long): Person = authenticated(userId) { server, account ->
        val me = client.me(server, account.token)
        if (me.user.id != userId) throw ApiError.InvalidResponse()
        remember(server, SignIn(me.user, account.token, me.device.scope), account)
    }

    /** The copy is updated exclusively by the next sync, including for a playback sign-in. */
    suspend fun change(userId: Long, instance: String, id: Long, change: ItemChange, value: Boolean) =
        withToken(userId) { server, token ->
            if (server.info.instanceId != instance) throw ApiError.InstanceChanged()
            client.change(server, token, id, change, value)
        }

    /** What the person wants to hear and read, on every device (7.8). */
    suspend fun prefs(userId: Long, instance: String): TrackPrefs =
        read(userId, instance) { server, token -> client.prefs(server, token) }

    suspend fun setPrefs(userId: Long, instance: String, prefs: TrackPrefs) =
        write(userId, instance) { server, token -> client.setPrefs(server, token, prefs) }

    /** Keeps a choice for the season or the series [id]. */
    suspend fun setPrefs(userId: Long, instance: String, id: Long, prefs: TrackPrefs) =
        write(userId, instance) { server, token -> client.setPrefs(server, token, id, prefs) }

    /** What is told of a playback. The number in it keeps one that is sent twice from counting twice. */
    suspend fun progress(userId: Long, instance: String, report: ProgressReport) =
        write(userId, instance) { server, token -> client.progress(server, token, report) }

    internal suspend fun file(userId: Long, instance: String, id: Long): MediaFile =
        read(userId, instance) { server, token -> client.file(server, token, id) }

    internal suspend fun media(userId: Long, instance: String, path: String, query: List<Pair<String, String>> = emptyList()): MediaSource =
        read(userId, instance) { server, token -> client.media(server, token, path, query) }

    /** What the connected server encodes. It is as the server said when it was last checked. */
    suspend fun encoders(userId: Long, instance: String): Encoders =
        read(userId, instance) { server, _ -> server.info.transcode }

    internal suspend fun prepare(userId: Long, instance: String, file: Long, body: JsonObject): String? =
        read(userId, instance) { server, token -> client.prepare(server, token, file, body) }

    /** [begin] gives what takes the pieces. It is called again when the whole has to come again. */
    internal suspend fun attachment(userId: Long, instance: String, file: MediaFile, idx: Int, begin: () -> (ByteArray, Int) -> Unit) =
        read(userId, instance) { server, token -> client.attachment(server, token, file, idx, begin()) }

    /** The ways that the person's videos are coded. */
    suspend fun formats(userId: Long, instance: String): List<LibraryFormat> =
        read(userId, instance) { server, token -> client.libraries(server, token) }.flatMap { it.formats }.distinct()

    suspend fun waiting(userId: Long, instance: String, code: String): WaitingDevice =
        read(userId, instance) { server, token -> client.waiting(server, token, code) }

    /** Signs the waiting device in as [asUser], or as the person themselves. A code works once. */
    suspend fun approve(userId: Long, instance: String, code: String, asUser: Long? = null) =
        write(userId, instance) { server, token -> client.approve(server, token, code, asUser.takeIf { it != userId }) }

    /** Everyone a device can be signed in as: the person alone, unless they can manage the server here. */
    suspend fun users(userId: Long, instance: String): List<User> {
        val person = read()?.people?.firstOrNull { it.user.id == userId } ?: throw ApiError.SignedOut()
        if (!person.canAdminister) return listOf(person.user)
        return read(userId, instance) { server, token -> client.users(server, token) }
    }

    suspend fun libraries(userId: Long): List<Library> = authenticated(userId) { server, account ->
        client.libraries(server, account.token)
    }

    /** Only after confirmation. Never send a token to an unchecked address. */
    suspend fun logout(userId: Long): SignOut {
        val (server, instance, account) = lock.withLock {
            val account = saved.accounts.firstOrNull { it.user.id == userId } ?: return SignOut.REVOKED
            Triple(connected, saved.instanceId, account)
        }
        val result = if (server == null) SignOut.LOCAL_ONLY else try {
            client.logout(server, account.token)
            SignOut.REVOKED
        } catch (_: ApiError.SignedOut) {
            SignOut.REVOKED
        } catch (_: ApiError.NoAnswer) {
            SignOut.LOCAL_ONLY
        } catch (e: ApiError.Http) {
            // A reverse proxy can answer even when the server behind it is down.
            if (e.status !in 500..599) throw e
            SignOut.LOCAL_ONLY
        }
        val removedGen = forget(instance, account)
        if (removedGen != null) withContext(NonCancellable) { cleanup?.remove(userId, removedGen) }
        return result
    }

    // Another check of the server can have taken the connection away for a moment.
    private suspend fun server() = lock.withLock { connected ?: throw ApiError.NoAnswer() }

    /** One authenticated call for a person; the token stays inside sign-ins (5). */
    internal suspend fun <T> withToken(userId: Long, call: suspend (Server, String) -> T): T =
        authenticated(userId) { server, account -> call(server, account.token) }

    /**
     * A read that runs beside a refresh. A refresh checks the server again and replaces the
     * connection, which says nothing about this answer: ask again on the new one.
     */
    internal suspend fun <T> read(userId: Long, instance: String, call: suspend (Server, String) -> T): T {
        repeat(3) {
            // While a check is under way there is no connection to ask on. Wait for its outcome.
            val server = connecting.withLock { connectedServer() } ?: throw ApiError.NoAnswer()
            if (server.info.instanceId != instance) throw ApiError.InstanceChanged()
            try {
                return authenticated(userId, server) { _, account -> call(server, account.token) }
            } catch (_: Superseded) {
                currentCoroutineContext().ensureActive()
            }
        }
        throw ApiError.NoAnswer()
    }

    /** As [read], for what changes something. Once the server has done it, a connection lost since says nothing of it. */
    private suspend fun write(userId: Long, instance: String, call: suspend (Server, String) -> Unit) {
        var done = false
        try {
            read(userId, instance) { server, token ->
                if (!done) call(server, token)
                done = true
            }
        } catch (e: ApiError) {
            if (!done) throw e
        }
    }

    private class Superseded : CancellationException("Sign-in changed while the request was in flight")

    // Do not hold the storage lock over HTTP. A late 401 must not remove a newer token,
    // and a late 200 after sign-out, disconnect or replacement login must not proceed.
    private suspend fun <T> authenticated(userId: Long, on: Server? = null, call: suspend (Server, SignIn) -> T): T {
        val (server, account) = lock.withLock {
            val account = saved.accounts.firstOrNull { it.user.id == userId } ?: throw ApiError.SignedOut()
            (on ?: connected ?: throw ApiError.NoAnswer()) to account
        }
        try {
            val result = call(server, account)
            lock.withLock {
                if (connected !== server ||
                    saved.accounts.none { it.user.id == account.user.id && it.token == account.token }
                ) {
                    throw Superseded()
                }
            }
            return result
        } catch (e: ApiError.SignedOut) {
            val removedGen = forget(server.info.instanceId, account)
            if (removedGen != null) withContext(NonCancellable) { cleanup?.remove(userId, removedGen) }
            throw e
        }
    }

    private suspend fun remember(server: Server, account: SignIn, previous: SignIn? = null): Person =
        lock.withLock {
            // A superseded request is not a rejection from the server. In particular a
            // successful /me from an earlier connection must never invalidate a token.
            if (connected !== server || (previous != null && previous !in saved.accounts)) {
                throw CancellationException("Sign-in changed while the request was in flight")
            }
            val index = saved.accounts.indexOfFirst { it.user.id == account.user.id }
            if (index < 0) {
                save(saved.accounts + account, lastUserId = account.user.id)
                bumpGeneration(account.user.id)
            } else if (saved.lastUserId != account.user.id || saved.accounts[index].person != account.person ||
                saved.accounts[index].token != account.token
            ) {
                val tokenChanged = saved.accounts[index].token != account.token
                save(saved.accounts.toMutableList().apply { this[index] = account }, lastUserId = account.user.id)
                if (tokenChanged) bumpGeneration(account.user.id)
            }
            account.person
        }

    private suspend fun forget(instance: String?, account: SignIn): Long? = withContext(NonCancellable) {
        var removedGeneration: Long? = null
        lock.withLock {
            val current = saved.accounts.firstOrNull { it.user.id == account.user.id && it.token == account.token }
            if (saved.instanceId == instance && current != null) {
                save(saved.accounts - current, pendingDeletes = saved.pendingDeletes + account.user.id)
                removedGeneration = bumpGeneration(account.user.id)
            }
        }
        removedGeneration
    }

    private fun bumpGeneration(userId: Long): Long {
        val next = (userGenerations[userId] ?: 0L) + 1L
        userGenerations[userId] = next
        return next
    }

    private fun bumpGenerations(accounts: Iterable<SignIn>) {
        for (account in accounts) bumpGeneration(account.user.id)
    }

    private suspend fun save(
        accounts: List<SignIn>,
        address: String? = saved.address,
        instanceId: String? = saved.instanceId,
        serverName: String? = saved.serverName,
        serverVersion: String? = saved.serverVersion,
        lastUserId: Long? = saved.lastUserId?.takeIf { id -> accounts.any { it.user.id == id } },
        pendingDeletes: Set<Long> = saved.pendingDeletes,
    ) {
        val next = Saved(
            saved.deviceId,
            address,
            instanceId,
            accounts,
            lastUserId,
            serverName,
            serverVersion,
            pendingDeletes,
        )
        withContext(NonCancellable) {
            try {
                storage.replace(json.encodeToString(next).encodeToByteArray())
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                throw SignInStorageUnavailable()
            }
            saved = next
        }
    }
}
