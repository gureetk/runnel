// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import ca.gureet.runnel.core.ApiError
import kotlinx.coroutines.*

internal fun countdown(ms: Long): String {
    val seconds = (ms.coerceAtLeast(0) + 999) / 1000
    return "${seconds / 60}:${(seconds % 60).toString().padStart(2, '0')}"
}

/** The deadline belongs to the code, not a particular visit to the foreground. */
internal suspend fun <T : Any> awaitApproval(
    deadline: Long,
    interval: Long,
    now: () -> Long,
    tick: (String) -> Unit,
    poll: suspend () -> T?,
): T? {
    val remaining = deadline - now()
    if (remaining <= 0) return null
    return try {
        withTimeoutOrNull(remaining) {
            val timer = launch {
                while (isActive) {
                    val left = deadline - now()
                    if (left <= 0) break
                    tick(countdown(left))
                    delay((left - 1) % 1000 + 1)
                }
            }
            try {
                while (now() < deadline) {
                    delay(interval)
                    if (now() >= deadline) break
                    val approval = poll() ?: continue
                    // Elapsed time includes sleep, even if the timeout has not run yet.
                    return@withTimeoutOrNull approval.takeIf { now() < deadline }
                }
                null
            } finally {
                timer.cancel()
            }
        }
    } catch (_: ApiError.Expired) {
        null
    }
}

internal suspend fun responseTime(nanos: () -> Long = System::nanoTime, probe: suspend () -> Unit): Double {
    val samples = List(10) {
        val start = nanos()
        probe()
        nanos() - start
    }.sorted()
    return (samples[4] + samples[5]) / 2_000_000.0
}
