// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlin.uuid.Uuid

/** Implementations encrypt at rest and do file and key operations off the UI thread. */
interface SignInStorage {
    /** Null means absent or conclusively unusable. Throw for failures worth retrying. */
    suspend fun read(): ByteArray?
    suspend fun replace(bytes: ByteArray)
}

class SignInStorageUnavailable : Exception("Could not open saved sign-ins")

data class SavedServer(val address: String, val instanceId: String, val people: List<Person>)

@Serializable
private class Saved(
    val deviceId: String,
    val address: String? = null,
    val instanceId: String? = null,
    val accounts: List<SignIn> = emptyList(),
)

/** One per installation. A saved address must be checked again before its tokens can be used. */
class SignIns private constructor(
    private val client: RunnelClient,
    private val storage: SignInStorage,
    private val device: Device,
    private var saved: Saved,
) {
    companion object {
        suspend fun open(client: RunnelClient, storage: SignInStorage, deviceName: String): SignIns = try {
            val saved = storage.read()?.let { decode(it) } ?: Saved(Uuid.random().toString()).also {
                storage.replace(json.encodeToString(it).encodeToByteArray())
            }
            SignIns(client, storage, client.device(saved.deviceId, shortName(deviceName)), saved)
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

    suspend fun read(): SavedServer? = lock.withLock {
        val current = saved
        SavedServer(current.address ?: return null, current.instanceId ?: return null,
            current.accounts.map { it.person })
    }

    suspend fun connect(address: String, advertisedId: String? = null): Server = connecting.withLock {
        // A failed recheck must not leave the previous connection usable.
        lock.withLock { connected = null }
        val server = client.check(address, advertisedId)
        lock.withLock {
            if (server.address != saved.address || server.info.instanceId != saved.instanceId) {
                val accounts = if (server.info.instanceId == saved.instanceId) saved.accounts else emptyList()
                save(accounts, server.address, server.info.instanceId)
            }
            connected = server
        }
        server
    }

    suspend fun login(name: String, password: String): Person {
        val server = server()
        return remember(server, client.login(server, device, name, password))
    }

    suspend fun startPairing(): Pairing = client.start(server(), device)

    suspend fun poll(pairing: Pairing): Person? {
        val server = server()
        if (pairing.server !== server) throw ApiError.Expired()
        val account = client.poll(pairing) ?: return null
        return remember(server, account)
    }

    /** Check the chosen person's token and refresh their name, scope and admin flag. */
    suspend fun select(userId: Long): Person = authenticated(userId) { server, account ->
        val me = client.me(server, account.token)
        if (me.user.id != userId) throw ApiError.InvalidResponse()
        remember(server, SignIn(me.user, account.token, me.device.scope), account)
    }

    suspend fun libraries(userId: Long): List<Library> = authenticated(userId) { server, account ->
        client.libraries(server, account.token)
    }

    suspend fun logout(userId: Long) = authenticated(userId) { server, account ->
        client.logout(server, account.token)
        forget(server, account)
    }

    private suspend fun server() = lock.withLock { checkNotNull(connected) { "Connect first" } }

    // Do not hold the storage lock over HTTP. A late 401 must not remove a newer token.
    private suspend fun <T> authenticated(userId: Long, call: suspend (Server, SignIn) -> T): T {
        val (server, account) = lock.withLock {
            val account = saved.accounts.firstOrNull { it.user.id == userId } ?: throw ApiError.SignedOut()
            checkNotNull(connected) { "Connect first" } to account
        }
        try {
            return call(server, account)
        } catch (e: ApiError.SignedOut) {
            forget(server, account)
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
                save(saved.accounts + account)
            } else if (saved.accounts[index].person != account.person || saved.accounts[index].token != account.token) {
                save(saved.accounts.toMutableList().apply { this[index] = account })
            }
            account.person
        }

    private suspend fun forget(server: Server, account: SignIn) = withContext(NonCancellable) {
        lock.withLock {
            val current = saved.accounts.firstOrNull { it.token == account.token }
            if (saved.instanceId == server.info.instanceId && current != null) {
                save(saved.accounts - current)
            }
        }
    }

    private suspend fun save(
        accounts: List<SignIn>,
        address: String? = saved.address,
        instanceId: String? = saved.instanceId,
    ) {
        val next = Saved(saved.deviceId, address, instanceId, accounts)
        withContext(NonCancellable) {
            storage.replace(json.encodeToString(next).encodeToByteArray())
            saved = next
        }
    }
}
