// SPDX-License-Identifier: GPL-3.0-or-later
plugins {
    kotlin("multiplatform")
    kotlin("plugin.serialization")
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
    sourceSets {
        val ktor = "3.6.3"
        commonMain.dependencies {
            implementation("io.ktor:ktor-client-core:$ktor")
            implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.13.0")
            implementation("org.jetbrains.kotlinx:kotlinx-coroutines-core:1.11.0")
        }
        androidMain.dependencies { implementation("io.ktor:ktor-client-okhttp:$ktor") }
        jvmMain.dependencies { implementation("io.ktor:ktor-client-okhttp:$ktor") }
        commonTest.dependencies {
            implementation(kotlin("test"))
            implementation("io.ktor:ktor-client-mock:$ktor")
            implementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.11.0")
        }
    }
}

// A supplied binary must be exercised even if the last unit test run was green.
tasks.named<Test>("jvmTest") {
    val server = providers.environmentVariable("RUNNEL_TEST_BINARY")
    if (server.isPresent) {
        inputs.file(server)
        outputs.upToDateWhen { false }
    }
}
