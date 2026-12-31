// SPDX-License-Identifier: GPL-3.0-or-later
import java.io.OutputStream
import java.security.DigestInputStream
import java.security.MessageDigest
import java.util.HexFormat
import java.util.zip.ZipFile

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

android {
    namespace = "ca.gureet.runnel"
    compileSdk { version = release(37) { minorApiLevel = 2 } }

    defaultConfig {
        applicationId = "ca.gureet.runnel"
        minSdk = 26
        targetSdk = 37
        versionCode = 1
        versionName = "0.1.0"
        ndk.abiFilters += setOf("arm64-v8a", "armeabi-v7a")
    }
    buildFeatures {
        compose = true
        buildConfig = true
    }
    testOptions.unitTests.isIncludeAndroidResources = true
}

// D100. Resolve the release AAR itself before Android transforms it.
val mpv = "ca.gureet.plasma:libmpv:0.42.0-plasma.1"
val mpvArchive = configurations.create("mpvArchive") {
    isCanBeConsumed = false
    isTransitive = false
}

val verifyMpv = tasks.register("verifyMpv") {
    inputs.files(mpvArchive)
    doLast {
        val archive = inputs.files.singleFile
        val sha256 = MessageDigest.getInstance("SHA-256")
        archive.inputStream().buffered().use { input ->
            DigestInputStream(input, sha256).transferTo(OutputStream.nullOutputStream())
        }
        // SHA256SUMS from release v0.42.0-plasma.1
        val actual = HexFormat.of().formatHex(sha256.digest())
        check(actual == "eac5bf69a0714dca9f9b9d23204bbbd7a9e9649c5a51cb96545ff5fc97f0ad3f") {
            "Unexpected SHA-256 for ${archive.name}: $actual"
        }
    }
}

tasks.named("preBuild") { dependsOn(verifyMpv) }

dependencies {
    implementation(mpv)
    mpvArchive(mpv)
    implementation(project(":core"))
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.11.0")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.11.1")
    implementation("com.google.zxing:core:3.6.0")
    implementation("androidx.activity:activity-compose:1.13.1")
    implementation("androidx.tv:tv-material:1.1.0")
    implementation("androidx.compose.ui:ui:1.13.1")
    implementation("androidx.compose.foundation:foundation:1.13.1")
    implementation("io.coil-kt.coil3:coil-compose:3.7.0")
    implementation("io.coil-kt.coil3:coil-network-okhttp:3.7.0")

    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.11.0")
    testImplementation("androidx.sqlite:sqlite-framework:2.7.1")
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.robolectric:robolectric:4.18.1")
    testImplementation("androidx.compose.ui:ui-test-junit4:1.13.1")
    debugImplementation("androidx.compose.ui:ui-test-manifest:1.13.1")
}

tasks.withType<Test>().configureEach {
    // Keep Robolectric native rendering state isolated between test classes.
    forkEvery = 1
    inputs.dir("src/testDebug/screenshots")
    inputs.property("recordGallery", providers.environmentVariable("RECORD_GALLERY").orElse("0"))
}

tasks.register("checkDebugApk") {
    dependsOn("assembleDebug")
    val apk = layout.buildDirectory.file("outputs/apk/debug/tv-debug.apk")
    inputs.file(apk)
    doLast {
        ZipFile(apk.get().asFile).use { zip ->
            for (abi in listOf("arm64-v8a", "armeabi-v7a")) {
                for (lib in listOf("libmpv.so", "libplayer.so", "libsqliteJni.so")) {
                    val path = "lib/$abi/$lib"
                    check((zip.getEntry(path)?.size ?: 0) > 0) { "Missing or empty $path" }
                }
            }
        }
    }
}
