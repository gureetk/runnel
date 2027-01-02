// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel

import android.os.Build
import android.os.Trace
import ca.gureet.runnel.core.Marks
import java.util.concurrent.atomic.AtomicInteger

/**
 * The steps of a start as sections of a system trace (docs/19-tv-app.md, Start of a playback).
 * A step can begin on one thread and end on another, which Android takes from version 10 on.
 */
internal object TraceMarks : Marks {
    private val count = AtomicInteger()

    override fun begin(step: Marks.Step) = count.incrementAndGet().also {
        if (Build.VERSION.SDK_INT >= 29) Trace.beginAsyncSection(step.label, it)
    }

    override fun end(step: Marks.Step, mark: Int) {
        if (Build.VERSION.SDK_INT >= 29) Trace.endAsyncSection(step.label, mark)
    }
}
