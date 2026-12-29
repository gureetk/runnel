// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import ca.gureet.runnel.core.*
import kotlinx.coroutines.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

@OptIn(ExperimentalCoroutinesApi::class)
class TimingTest {
    @Test
    fun countdownRoundsUpAndStopsAtZero() {
        assertEquals("10:00", countdown(600000))
        assertEquals("9:41", countdown(580001))
        assertEquals("0:01", countdown(1))
        assertEquals("0:00", countdown(-1))
    }

    @Test
    fun approvalUsesTheIntervalAndStopsBothLoops() = runTest {
        val polls = mutableListOf<Long>()
        val ticks = mutableListOf<String>()
        val iris = Person(User(1, "Iris", false), Scope.PLAYBACK)
        val person = awaitApproval(10_000, 1350, { currentTime }, { ticks.add(it) }) {
            polls.add(currentTime)
            if (polls.size == 2) iris else null
        }
        advanceUntilIdle()
        assertEquals(iris, person)
        assertEquals(listOf(1350L, 2700L), polls)
        assertEquals(listOf("0:10", "0:09", "0:08"), ticks)
    }

    @Test
    fun leavingCancelsAnInFlightPollAndTimeAwayStillCounts() = runTest {
        var cancelled = false
        val foreground = launch {
            awaitApproval(3000, 500, { currentTime }, {}) {
                try {
                    awaitCancellation()
                } finally {
                    cancelled = true
                }
            }
        }
        advanceTimeBy(1000)
        foreground.cancelAndJoin()
        assertTrue(cancelled)
        advanceTimeBy(2500)
        assertNull(awaitApproval(3000, 500, { currentTime }, {}) { error("expired in background") })
    }

    @Test
    fun eitherServerOrDeadlineCanExpireTheCode() = runTest {
        assertNull(awaitApproval(9000, 500, { currentTime }, {}) { throw ApiError.Expired() })
        assertEquals(500L, currentTime)
        assertNull(awaitApproval(2000, 500, { currentTime }, {}) { awaitCancellation() })
        assertEquals(2000L, currentTime)
    }

    @Test
    fun aReplyThatArrivesAtTheDeadlineCannotBeAccepted() = runTest {
        var elapsed = 0L
        val result = awaitApproval(2000, 500, { elapsed }, {}) {
            elapsed = 2000
            Person(User(1, "Iris", false), Scope.PLAYBACK)
        }
        assertNull(result)
        assertEquals(500L, currentTime)
    }

    @Test
    fun tenSamplesUseTheMeanOfTheTwoMiddleTimes() = runTest {
        var now = 0L
        val times = listOf(80, 5, 101, 1, 4, 2, 3, 8, 15, 20).iterator()
        val result = responseTime({ now }) { now += times.next() * 1_000_000L }
        assertFalse(times.hasNext())
        assertEquals(6.5, result, 0.001)
    }
}
