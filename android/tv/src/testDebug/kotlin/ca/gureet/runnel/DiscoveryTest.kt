// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import ca.gureet.runnel.core.DiscoveryResult
import ca.gureet.runnel.core.ServerCandidate
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
@OptIn(ExperimentalCoroutinesApi::class)
class DiscoveryTest {
    @Test
    @Suppress("DEPRECATION")
    fun legacyBusyAfterTimeoutRetriesTheSameCandidate() = runTest {
        val silent = NsdServiceInfo()
        val next = NsdServiceInfo().apply {
            host = java.net.InetAddress.getByName("192.0.2.2")
            port = 8610
            setAttribute("id", "second")
        }
        lateinit var pending: NsdManager.ResolveListener
        var attempts = 0
        val results = flowOf(silent, next).scanCandidates(false, { service ->
            resolve({ listener ->
                when {
                    service === silent -> pending = listener
                    ++attempts <= 16 -> {
                        listener.onResolveFailed(next, NsdManager.FAILURE_ALREADY_ACTIVE)
                        if (attempts == 16) pending.onServiceResolved(silent)
                    }
                    else -> listener.onServiceResolved(next)
                }
            }, {})
        }) {
            assertEquals("second", it.advertisedId)
            DiscoveryResult.ServerUpdate("Juniper", 37)
        }.toList()
        assertEquals(17, attempts)
        assertEquals("Juniper", (results.single() as DiscoveryResult.ServerUpdate).name)
    }

    @Test
    fun resolutionTimesOutAndSlowProbesNeverHoldTheResolutionSlot() = runTest {
        val silent = NsdServiceInfo()
        val slow = NsdServiceInfo()
        val fast = NsdServiceInfo()
        for (parallel in listOf(false, true)) {
            val events = mutableListOf<String>()
            val listeners = mutableListOf<NsdManager.ResolveListener>()
            val scan = flowOf(silent, slow, fast).scanCandidates(parallel, { service ->
                when (service) {
                    silent -> resolve({ listeners.add(it) }, { listeners.remove(it) })
                    slow -> ServerCandidate("192.0.2.1", "slow")
                    else -> ServerCandidate("192.0.2.2", "fast")
                }
            }) {
                events.add(it.advertisedId)
                if (it.advertisedId == "slow") awaitCancellation()
                DiscoveryResult.ServerUpdate("Juniper", 37)
            }.onEach { events.add((it as DiscoveryResult.ServerUpdate).name) }.launchIn(this)
            runCurrent()
            assertEquals(1, listeners.size)
            if (parallel) assertTrue("Juniper" in events) else assertTrue(events.isEmpty())
            advanceTimeBy(3001)
            assertTrue(listeners.isEmpty())
            assertEquals(listOf("slow", "fast", "Juniper"), events)
            scan.cancelAndJoin()
        }
    }

    @Test
    fun leavingStopsEveryOutstandingListenerAndToleratesALateCallback() = runTest {
        val listeners = mutableListOf<NsdManager.ResolveListener>()
        val stopped = mutableListOf<NsdManager.ResolveListener>()
        val scan = flowOf(NsdServiceInfo(), NsdServiceInfo()).scanCandidates(true, {
            resolve({ listeners.add(it) }, {
                stopped.add(it)
                throw IllegalArgumentException("already resolved")
            })
        }) { error("unexpected probe") }.launchIn(this)
        runCurrent()
        assertEquals(2, listeners.size)
        scan.cancelAndJoin()
        assertEquals(listeners.toSet(), stopped.toSet())
        listeners.forEach { it.onServiceResolved(NsdServiceInfo()) }
    }

    @Test
    fun multicastIsAskedForOnlyWhileLooking() = runTest {
        val wifi = androidx.test.core.app.ApplicationProvider.getApplicationContext<android.content.Context>()
            .getSystemService(android.net.wifi.WifiManager::class.java)
        val lock = wifi.createMulticastLock("test")
        val scan = flow<Int> { awaitCancellation() }.holding(lock).launchIn(this)
        assertFalse(lock.isHeld)
        runCurrent()
        assertTrue(lock.isHeld)
        scan.cancelAndJoin()
        assertFalse(lock.isHeld)
        // A search that fails gives it back too.
        flow<Int> { error("no network") }.holding(lock).catch { }.collect()
        assertFalse(lock.isHeld)
    }
}
