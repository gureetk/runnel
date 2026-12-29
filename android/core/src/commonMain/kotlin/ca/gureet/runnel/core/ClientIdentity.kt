// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

/** The sign-in name and X-Runnel-Client header share one version (D61). */
class ClientIdentity(val app: String, private val version: String, platform: String) {
    val client = "$app/$version"
    val header = "$client ($platform)"

    // Match internal/api/client.go. Pre-release and build labels do not affect the minimum.
    internal fun below(minimum: String): Boolean {
        fun parts(text: String): List<Int>? {
            val fields = text.removePrefix("v").substringBefore('-').substringBefore('+').split('.')
            if (fields.size != 3) return null
            return fields.map { if (it.length > 9) return null else it.toIntOrNull() ?: return null }
        }
        val have = parts(version) ?: return false
        val need = parts(minimum) ?: return false
        for (i in have.indices) if (have[i] != need[i]) return have[i] < need[i]
        return false
    }
}
