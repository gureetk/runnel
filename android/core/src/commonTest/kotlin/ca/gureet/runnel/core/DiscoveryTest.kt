// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import io.ktor.client.engine.mock.respond
import io.ktor.http.HttpStatusCode
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.asFlow
import kotlinx.coroutines.flow.mapNotNull
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.test.runTest
import kotlin.test.*

class DiscoveryTest {
    @Test
    fun failedAndOutdatedCandidatesDoNotHideTheNextServer() = runTest {
        fake { request ->
            assertNull(request.headers["Authorization"])
            when (request.url.host) {
                "192.0.2.2" -> respond("""{"error":{"code":"internal"}}""", HttpStatusCode.InternalServerError)
                "192.0.2.3" -> respond(INFO.replace("38", "37").replace("Orchid", "Clover"))
                "192.0.2.4" -> respond("<html>")
                "192.0.2.5" -> error("offline")
                "192.0.2.6" -> respond(INFO.replace("alpha", "different").replace("38", "37"))
                else -> respond(INFO)
            }
        }.use { client ->
            val results = (1..7).asFlow().mapNotNull { n ->
                client.discoverCandidate {
                    if (n == 1) error("resolution failed")
                    ServerCandidate("192.0.2.$n", "alpha")
                }
            }.toList()
            assertEquals(2, results.size)
            val old = assertIs<DiscoveryResult.ServerUpdate>(results.first())
            assertEquals("Clover", old.name)
            assertEquals(37, old.revision)
            val current = assertIs<DiscoveryResult.Available>(results.last())
            assertEquals("Orchid", current.server.info.name)
            assertEquals("http://192.0.2.7:8610", current.server.address)
        }
    }

    @Test
    fun anAppUpdateStillStopsAllFurtherRequests() = runTest {
        var requests = 0
        fake {
            requests++
            respond("""{"error":{"code":"client_too_old"},"min_client":{"runnel-androidtv":"2.0.0"}}""",
                HttpStatusCode.BadRequest)
        }.use { client ->
            repeat(2) {
                val result = client.discoverCandidate { ServerCandidate(ADDRESS, "alpha") }
                assertEquals("2.0.0", assertIs<DiscoveryResult.AppUpdate>(result).minimum)
            }
            assertEquals(1, requests)
        }
    }

    @Test
    fun cancellingTheScanStillStopsDiscovery() = runTest {
        fake { error("no probe expected") }.use { client ->
            assertFailsWith<CancellationException> {
                client.discoverCandidate { throw CancellationException() }
            }
        }
    }
}
