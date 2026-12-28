// SPDX-License-Identifier: GPL-3.0-or-later
plugins {
    kotlin("multiplatform")
    id("com.android.kotlin.multiplatform.library")
}

kotlin {
    android {
        namespace = "ca.gureet.runnel.core"
        compileSdk { version = release(37) { minorApiLevel = 2 } }
        minSdk = 26
        withHostTest {}
    }
    jvm()
    sourceSets.commonTest.dependencies { implementation(kotlin("test")) }
}
