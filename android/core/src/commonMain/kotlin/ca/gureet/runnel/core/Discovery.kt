// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

import kotlinx.coroutines.CancellationException

class ServerCandidate(val address: String, val advertisedId: String)

sealed interface DiscoveryResult {
    class Available(val server: Server) : DiscoveryResult
    class ServerUpdate(val name: String, val revision: Int) : DiscoveryResult
    class AppUpdate(val minimum: String?) : DiscoveryResult
}

/** Isolate both resolution and the credential-free probe from the rest of the scan. */
suspend fun RunnelClient.discoverCandidate(resolve: suspend () -> ServerCandidate?): DiscoveryResult? {
    return try {
        val candidate = resolve() ?: return null
        DiscoveryResult.Available(check(candidate.address, candidate.advertisedId))
    } catch (e: ApiError.ServerTooOld) {
        DiscoveryResult.ServerUpdate(e.name, e.revision)
    } catch (e: ApiError.AppTooOld) {
        DiscoveryResult.AppUpdate(e.minimum)
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        null
    }
}
