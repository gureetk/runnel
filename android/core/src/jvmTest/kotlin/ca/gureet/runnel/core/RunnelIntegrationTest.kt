// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.ServerSocket
import java.net.URI
import java.nio.file.Files
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assume.assumeNotNull
import kotlin.test.*

class RunnelIntegrationTest {
    @Test
    fun signInAgainstRunnel() {
        val binary = System.getenv("RUNNEL_TEST_BINARY")
        assumeNotNull(binary)
        val port = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
        val address = "http://127.0.0.1:$port"
        val data = Files.createTempDirectory("runnel-test").toFile()
        fun command(action: String) = ProcessBuilder(binary, action).apply {
            environment().apply {
                put("RUNNEL_LISTEN", "127.0.0.1:$port")
                put("RUNNEL_DATA", data.path)
                put("RUNNEL_NAME", "Orchid")
                put("RUNNEL_UPDATE_CHECK", "off")
                put("RUNNEL_NIGHTLY_BACKUP", "off")
            }
            redirectError(ProcessBuilder.Redirect.DISCARD)
        }

        val process = command("serve").redirectOutput(ProcessBuilder.Redirect.DISCARD).start()
        val client = RunnelClient(ClientIdentity("runnel-androidtv", "0.1.0", "android-tv"))
        try {
            runBlocking {
                withTimeout(30_000) {
                    while (true) {
                        check(process.isAlive)
                        try {
                            assertFalse(client.check(address).info.setupDone)
                            break
                        } catch (_: ApiError.NoAnswer) {
                            delay(100)
                        }
                    }
                }
                val setup = command("setup-code").start()
                check(setup.waitFor(10, TimeUnit.SECONDS) && setup.exitValue() == 0)
                val code = setup.inputStream.bufferedReader().use { it.readText().trim() }
                val first = request("POST", address, "setup", """{"code":"$code","name":"Iris",
                    "password":"violet petals","device":{"id":"first"}}""")
                val admin = json.decodeFromString<SignIn>(first)
                val server = client.check(address)
                assertTrue(server.info.setupDone)

                val device = client.device("second", "Orchid TV")
                assertFailsWith<ApiError.WrongPassword> {
                    client.login(server, device, "Iris", "wrong password")
                }
                val login = client.login(server, device, "Iris", "violet petals")
                assertEquals(admin.user, login.user)
                assertTrue(login.person.canAdminister)
                assertEquals(login.user, client.me(server, login.token).user)
                assertTrue(client.libraries(server, login.token).isEmpty())

                // Nothing chosen yet. What is set replaces all of it, null languages included.
                assertEquals(TrackPrefs(subMode = "auto"), client.prefs(server, login.token))
                val japanese = TrackPrefs("jpn", "eng", "on", "FLAC 2.0", 2, "Signs & Songs", false)
                client.setPrefs(server, login.token, japanese)
                assertEquals(japanese, client.prefs(server, login.token))
                client.setPrefs(server, login.token, TrackPrefs(subMode = "off"))
                assertEquals(TrackPrefs(subMode = "off"), client.prefs(server, login.token))

                val pairing = client.start(server, client.device("third", "Poppy TV"))
                assertNull(client.poll(pairing))
                request("POST", address, "auth/pair/approve", """{"code":"${pairing.code}"}""", login.token)
                val paired = assertNotNull(client.poll(pairing))
                assertEquals(login.user, paired.user)
                assertEquals(Scope.PLAYBACK, paired.scope)
                assertFalse(paired.person.canAdminister)
                assertEquals(Scope.PLAYBACK, client.me(server, paired.token).device.scope)
                // A spent code takes exactly the same 410 path as a timed-out code.
                assertFailsWith<ApiError.Expired> { client.poll(pairing) }

                // The paired TV lets another one in, as its own person and no one else.
                val next = client.start(server, client.device("fifth", "Fern TV"))
                val waiting = client.waiting(server, paired.token, next.code.lowercase())
                assertEquals(listOf(next.code, "Fern TV", "runnel-androidtv/0.1.0"),
                    listOf(waiting.code, waiting.name, waiting.client))
                assertFailsWith<ApiError.PlaybackOnly> { client.users(server, paired.token) }
                client.setPrefs(server, paired.token, japanese)
                client.approve(server, paired.token, next.code, null)
                assertEquals(login.user, assertNotNull(client.poll(next)).user)
                assertFailsWith<ApiError.Expired> { client.waiting(server, paired.token, next.code) }
                assertFailsWith<ApiError.Expired> { client.waiting(server, paired.token, "222222") }

                // An admin can let a device in as somebody else.
                request("POST", address, "admin/users", """{"name":"Kai","password":"amber petals"}""", login.token)
                val kai = client.users(server, login.token).single { it.name == "Kai" }
                val theirs = client.start(server, client.device("sixth", "Kai’s TV"))
                client.approve(server, login.token, theirs.code, kai.id)
                assertEquals(409, assertFailsWith<ApiError.Http> {
                    client.approve(server, login.token, theirs.code, kai.id)
                }.status)
                assertEquals(kai, assertNotNull(client.poll(theirs)).user)

                client.logout(server, paired.token)
                assertFailsWith<ApiError.SignedOut> { client.me(server, paired.token) }

                // Changing the password can withdraw an approved but unclaimed code (404).
                val pending = client.start(server, client.device("fourth", "Lily TV"))
                request("POST", address, "auth/pair/approve", """{"code":"${pending.code}"}""", login.token)
                request("PUT", address, "auth/me/password",
                    """{"current":"violet petals","new":"lilac petals","sign_out_others":true}""", login.token)
                assertFailsWith<ApiError.Expired> { client.poll(pending) }

                client.logout(server, login.token)
                assertFailsWith<ApiError.SignedOut> { client.libraries(server, login.token) }
            }
        } finally {
            client.close()
            process.destroy()
            if (!process.waitFor(10, TimeUnit.SECONDS)) process.destroyForcibly().waitFor()
            data.deleteRecursively()
        }
    }

    // The other device sets up the server, approves codes and changes the password.
    private fun request(method: String, address: String, path: String, body: String, token: String? = null): String {
        val connection = URI("$address/api/v1/$path").toURL().openConnection() as HttpURLConnection
        try {
            connection.requestMethod = method
            connection.instanceFollowRedirects = false
            connection.connectTimeout = 5000
            connection.readTimeout = 10000
            connection.doOutput = true
            connection.setRequestProperty("Content-Type", "application/json")
            if (token != null) connection.setRequestProperty("Authorization", "Bearer $token")
            connection.outputStream.use { it.write(body.encodeToByteArray()) }
            val expected = if (token == null) 200 else if (path == "admin/users") 201 else 204
            assertEquals(expected, connection.responseCode)
            return connection.inputStream.bufferedReader().use { it.readText() }
        } finally {
            connection.disconnect()
        }
    }
}
