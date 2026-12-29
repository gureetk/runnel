// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import ca.gureet.runnel.core.ApiError
import ca.gureet.runnel.core.DiscoveryResult
import ca.gureet.runnel.core.RunnelClient
import ca.gureet.runnel.core.ServerCandidate
import ca.gureet.runnel.core.discoverCandidate
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.mapNotNull
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

/** Collect while looking for servers, after obtaining local network access. */
internal fun RunnelClient.discover(nsd: NsdManager): Flow<DiscoveryResult> =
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
        discoverCandidate {
            val resolved = nsd.resolve(service) ?: return@discoverCandidate null
            val id = resolved.attributes["id"]?.decodeToString() ?: return@discoverCandidate null
            @Suppress("DEPRECATION")
            val host = resolved.host?.hostAddress ?: return@discoverCandidate null
            val address = if (':' in host) "[$host]" else host
            ServerCandidate("http://$address:${resolved.port}", id)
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
