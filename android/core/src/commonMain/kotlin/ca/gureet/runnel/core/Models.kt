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
    val transcode: Encoders = Encoders(),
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

/**
 * A choice of languages for everything a person watches (7.8). [subMode] is one of [SUB_MODES], or
 * a way of showing subtitles that a newer server has. A null language is the file's own default.
 */
@Serializable
data class TrackPrefs(
    @SerialName("audio_lang") val audio: String? = null,
    @SerialName("sub_lang") val subtitles: String? = null,
    @SerialName("sub_mode") val subMode: String,
    // What the chosen tracks looked like. They go with the language they belong to.
    @SerialName("audio_title") val audioTitle: String? = null,
    @SerialName("audio_channels") val audioChannels: Int? = null,
    @SerialName("sub_title") val subTitle: String? = null,
    @SerialName("sub_forced") val subForced: Boolean? = null,
) {
    fun withAudio(language: String?) =
        if (language == audio) this else copy(audio = language, audioTitle = null, audioChannels = null)
    fun withSubtitles(language: String?) =
        if (language == subtitles) this else copy(subtitles = language, subTitle = null, subForced = null)
}

/** Never, only what is in another language, when the audio is in another language, and always. */
val SUB_MODES = listOf("off", "forced", "auto", "on")

@Serializable
internal class PrefsAnswer(val defaults: TrackPrefs)

/** A device that shows a pairing code and waits to be let in. */
class WaitingDevice(val code: String, val name: String, val client: String)

@Serializable
internal class WaitingCode(val code: String, val device: WaitingCodeDevice)

@Serializable
internal class WaitingCodeDevice(val name: String, val client: String = "")

@Serializable
internal class Users(val users: List<User>)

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

@Serializable(with = LibraryKindWire::class)
enum class LibraryKind(val wire: String) {
    MOVIES("movies"),
    SHOWS("shows"),
    MIXED("mixed"),
    VIDEOS("videos"),
    OTHER("other");

    companion object {
        fun of(wire: String): LibraryKind {
            if (wire.isBlank()) throw kotlinx.serialization.SerializationException("Blank library kind")
            return entries.firstOrNull { it.wire == wire } ?: OTHER
        }
    }
}

object LibraryKindWire : kotlinx.serialization.KSerializer<LibraryKind> {
    override val descriptor = kotlinx.serialization.descriptors.PrimitiveSerialDescriptor(
        "ca.gureet.runnel.core.LibraryKind",
        kotlinx.serialization.descriptors.PrimitiveKind.STRING,
    )

    override fun deserialize(decoder: kotlinx.serialization.encoding.Decoder): LibraryKind =
        LibraryKind.of(decoder.decodeString())

    override fun serialize(encoder: kotlinx.serialization.encoding.Encoder, value: LibraryKind) {
        encoder.encodeString(value.wire)
    }
}

@Serializable
data class Library(
    val id: Long,
    val name: String,
    val kind: LibraryKind = LibraryKind.OTHER,
    val items: Int,
    val unplayed: Int,
    /** The ways its videos are coded, the one with the most files first. */
    val formats: List<LibraryFormat> = emptyList(),
)

@Serializable
data class LibraryFormat(val codec: String, @SerialName("bit_depth") val bitDepth: Int = 8)
