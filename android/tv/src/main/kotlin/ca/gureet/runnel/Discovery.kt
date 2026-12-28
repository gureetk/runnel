// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import ca.gureet.runnel.core.ApiError
import ca.gureet.runnel.core.RunnelClient
import ca.gureet.runnel.core.Server
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.mapNotNull
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

/** Collect while looking for servers, after obtaining local network access. */
internal fun RunnelClient.discover(nsd: NsdManager): Flow<Server> =
    callbackFlow {
        val listener = object : NsdManager.DiscoveryListener {
            override fun onServiceFound(service: NsdServiceInfo) {
                trySend(service)
            }

            override fun onStartDiscoveryFailed(type: String, error: Int) {
                close(ApiError.NoAnswer())
            }

            override fun onDiscoveryStopped(type: String) { close() }
            override fun onDiscoveryStarted(type: String) = Unit
            override fun onStopDiscoveryFailed(type: String, error: Int) = Unit
            override fun onServiceLost(service: NsdServiceInfo) = Unit
        }
        nsd.discoverServices("_runnel._tcp", NsdManager.PROTOCOL_DNS_SD, listener)
        awaitClose {
            try {
                nsd.stopServiceDiscovery(listener)
            } catch (_: IllegalArgumentException) {
                // Android already removed the listener after a failed start.
            }
        }
    }.mapNotNull { service ->
        // Older Android releases resolve only one service at a time.
        val resolved = nsd.resolve(service) ?: return@mapNotNull null
        val id = resolved.attributes["id"]?.decodeToString() ?: return@mapNotNull null
        @Suppress("DEPRECATION")
        val host = resolved.host?.hostAddress ?: return@mapNotNull null
        val address = if (':' in host) "[$host]" else host
        try {
            check("http://$address:${resolved.port}", id)
        } catch (_: ApiError.NotRunnel) {
            null
        } catch (_: ApiError.NoAnswer) {
            null
        }
    }

// The one-shot API is available back to the app's minimum API level.
@Suppress("DEPRECATION")
private suspend fun NsdManager.resolve(service: NsdServiceInfo): NsdServiceInfo? =
    suspendCancellableCoroutine { continuation ->
        resolveService(service, object : NsdManager.ResolveListener {
            override fun onResolveFailed(info: NsdServiceInfo, error: Int) = continuation.resume(null)
            override fun onServiceResolved(info: NsdServiceInfo) = continuation.resume(info)
        })
    }
