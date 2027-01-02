// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

/** Puts the steps of a start on the device's own trace, where it has one. Called from any thread. */
interface Marks {
    /** Answers what [end] is to be told. */
    fun begin(step: Step): Int
    fun end(step: Step, mark: Int)

    /** What a person waits for between OK and the picture. */
    enum class Step(val label: String) {
        REPORT("Play: last report"),
        SERVER("Play: server"),
        DETAILS("Play: details"),
        KEEP("Play: keep details"),
        VERSION("Play: chosen version"),
        ENGINE("Play: start libmpv"),
        SCREEN("Play: wait for surface"),
        PICTURE("Play: file to first frame"),
    }

    object None : Marks {
        override fun begin(step: Step) = 0
        override fun end(step: Step, mark: Int) = Unit
    }
}

suspend fun <T> Marks.around(step: Marks.Step, block: suspend () -> T): T {
    val mark = begin(step)
    try {
        return block()
    } finally {
        end(step, mark)
    }
}
