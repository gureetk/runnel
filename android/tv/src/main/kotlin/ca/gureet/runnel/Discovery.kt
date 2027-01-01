// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import android.os.Build
import android.os.ext.SdkExtensions
import ca.gureet.runnel.core.ApiError
import ca.gureet.runnel.core.DiscoveryResult
import ca.gureet.runnel.core.RunnelClient
import ca.gureet.runnel.core.ServerCandidate
import ca.gureet.runnel.core.discoverCandidate
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.flow.onCompletion
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

/** Collect while looking for servers, after obtaining local network access. */
@Suppress("DEPRECATION")
internal fun RunnelClient.discover(nsd: NsdManager, wifi: WifiManager?): Flow<DiscoveryResult> =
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
    }.scanCandidates(canStopResolution(), { service ->
        resolve({ nsd.resolveService(service, it) }) { listener ->
            if (canStopResolution()) nsd.stopServiceResolution(listener)
        }
    }) { candidate -> discoverCandidate { candidate } }
        .holding(if (managesMulticast()) null else wifi?.createMulticastLock("runnel"))

/**
 * Wi-Fi drops multicast packets, which the servers' answers are, unless something asks for them.
 * Before T extensions 7 that is the app's job while it looks (NsdManager's documentation).
 */
internal fun <T> Flow<T>.holding(lock: WifiManager.MulticastLock?): Flow<T> =
    if (lock == null) this else onStart { lock.acquire() }.onCompletion { if (lock.isHeld) lock.release() }

private fun managesMulticast() = canStopResolution()

private fun canStopResolution() = Build.VERSION.SDK_INT >= 34 ||
    (Build.VERSION.SDK_INT >= 33 && SdkExtensions.getExtensionVersion(Build.VERSION_CODES.TIRAMISU) >= 7)

private class ResolutionBusy : Exception()

internal fun Flow<NsdServiceInfo>.scanCandidates(
    parallel: Boolean,
    resolve: suspend (NsdServiceInfo) -> ServerCandidate?,
    probe: suspend (ServerCandidate) -> DiscoveryResult?,
): Flow<DiscoveryResult> = channelFlow {
    // Older versions only support one resolution at a time. Never hold that slot over HTTP.
    val slot = Mutex()
    collect { service ->
        launch {
            suspend fun lookup() = withTimeoutOrNull(3_000) { resolve(service) }
            suspend fun legacyLookup(): ServerCandidate? {
                while (true) {
                    try {
                        return slot.withLock { lookup() }
                    } catch (_: ResolutionBusy) {
                        // The timed-out native lookup still owns Android’s slot. Rejoin
                        // the queue after a cancellable delay without holding the mutex.
                        delay(200)
                    }
                }
            }
            val candidate = try {
                if (parallel) lookup() else legacyLookup()
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                null
            }
            if (candidate != null) probe(candidate)?.let { send(it) }
        }
    }
}

@Suppress("DEPRECATION")
internal suspend fun resolve(
    start: (NsdManager.ResolveListener) -> Unit,
    stop: (NsdManager.ResolveListener) -> Unit,
): ServerCandidate? {
    val resolved = suspendCancellableCoroutine<NsdServiceInfo?> { continuation ->
        val listener = object : NsdManager.ResolveListener {
            override fun onResolveFailed(info: NsdServiceInfo, error: Int) {
                if (error == NsdManager.FAILURE_ALREADY_ACTIVE) {
                    continuation.resumeWith(Result.failure(ResolutionBusy()))
                } else continuation.resume(null)
            }
            override fun onServiceResolved(info: NsdServiceInfo) = continuation.resume(info)
        }
        start(listener)
        continuation.invokeOnCancellation {
            try {
                stop(listener)
            } catch (_: IllegalArgumentException) {
                // Resolution may already have finished before the stop reached Android.
            }
        }
    } ?: return null
    val id = resolved.attributes["id"]?.decodeToString() ?: return null
    val host = resolved.host?.hostAddress ?: return null
    val address = if (':' in host) "[$host]" else host
    return ServerCandidate("http://$address:${resolved.port}", id)
}
