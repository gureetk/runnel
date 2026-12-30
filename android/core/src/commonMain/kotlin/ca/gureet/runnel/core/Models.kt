// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** Only a successful /server check creates a destination for credentials. */
class Server internal constructor(val address: String, val info: ServerInfo)

@Serializable
class ServerInfo(
    val product: String,
    val name: String,
    val version: String,
    @SerialName("instance_id") val instanceId: String,
    @SerialName("setup_done") val setupDone: Boolean,
    /** The change feed's epoch (5, 3.1). Another epoch here never drops a copy; only another instance does. */
    val epoch: String = "",
    val api: Api,
)

@Serializable
class Api(
    val version: Int,
    val revision: Int = 0,
    val features: Set<String> = emptySet(),
    @SerialName("min_client") val minimum: Map<String, String> = emptyMap(),
)

@Serializable
internal class Device(val id: String, val name: String, val client: String)

@Serializable
data class User(val id: Long, val name: String, @SerialName("is_admin") val isAdmin: Boolean)

@Serializable
enum class Scope {
    @SerialName("full") FULL,
    @SerialName("playback") PLAYBACK,
    @SerialName("other") OTHER,
}

@Serializable
data class Person(val user: User, val scope: Scope) {
    val canAdminister get() = user.isAdmin && scope == Scope.FULL
}

// Keep secrets out of generated toString methods and out of the picker.
@Serializable
internal class SignIn(val user: User, val token: String, val scope: Scope = Scope.OTHER) {
    val person get() = Person(user, scope)
}

@Serializable
internal class Account(val user: User, val device: AccountDevice)

@Serializable
internal class AccountDevice(val scope: Scope = Scope.OTHER)

@Serializable
internal class Code(
    val code: String,
    val secret: String,
    @SerialName("expires_in_ms") val expiresInMs: Long,
    @SerialName("poll_every_ms") val pollEveryMs: Long,
)

class Pairing internal constructor(internal val server: Server, internal val ticket: Code) {
    val code get() = ticket.code
    val expiresInMs get() = ticket.expiresInMs
    val pollEveryMs get() = ticket.pollEveryMs
}

@Serializable
enum class LibraryKind {
    @SerialName("movies") MOVIES,
    @SerialName("shows") SHOWS,
    @SerialName("mixed") MIXED,
    @SerialName("videos") VIDEOS,
    @SerialName("other") OTHER,
}

@Serializable
data class Library(
    val id: Long,
    val name: String,
    val kind: LibraryKind = LibraryKind.OTHER,
    val items: Int,
    val unplayed: Int,
)
