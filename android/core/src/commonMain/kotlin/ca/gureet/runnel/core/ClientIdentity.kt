// SPDX-License-Identifier: GPL-3.0-or-later
package ca.gureet.runnel.core

/** The sign-in name and X-Runnel-Client header share one version (D61). */
class ClientIdentity(val app: String, version: String, platform: String) {
    val client = "$app/$version"
    val header = "$client ($platform)"
}
