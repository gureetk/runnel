// SPDX-License-Identifier: GPL-3.0-or-later
import java.io.OutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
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
    buildTypes {
        // It stays unsigned: no release key is configured, and a stand-in must not look like one.
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"))
        }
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

// What the native libraries call by name. Shrinking must leave all of it in, under these names.
val calledByName = listOf("event", "eventEndFile", "eventProperty", "logMessage", "nativeCreate").map { "dev/jdtech/mpv/MPVLib.$it" } +
    listOf("DriverKt.nativeOpen", "ConnectionKt.nativePrepare", "StatementKt.nativeStep").map { "androidx/sqlite/driver/bundled/BundledSQLite$it" }

/** The methods that a dex file has or calls, as "package/Class.method". */
fun methodsIn(dex: ByteArray): Set<String> {
    val file = ByteBuffer.wrap(dex).order(ByteOrder.LITTLE_ENDIAN)
    fun string(index: Int): String {
        var at = file.getInt(file.getInt(0x3c) + index * 4)
        while (file.get(at++) < 0) Unit // The length comes first.
        val end = generateSequence(at) { it + 1 }.first { file.get(it) == 0.toByte() }
        return String(dex, at, end - at)
    }
    val methods = file.getInt(0x5c)
    return List(file.getInt(0x58)) { index ->
        val type = file.getShort(methods + index * 8).toInt() and 0xffff
        string(file.getInt(file.getInt(0x44) + type * 4)).removeSurrounding("L", ";") + "." + string(file.getInt(methods + index * 8 + 4))
    }.toSet()
}

for ((build, name) in listOf("Debug" to "debug/tv-debug.apk", "Release" to "release/tv-release-unsigned.apk")) tasks.register("check${build}Apk") {
    dependsOn("assemble$build")
    val apk = layout.buildDirectory.file("outputs/apk/$name")
    // The rules that went into the release's compile profile, under the names that shrinking gave them.
    // What the manifest names keeps its own.
    val profile = layout.buildDirectory.file("intermediates/combined_art_profile/release/compileReleaseArtProfile/baseline-prof.txt")
        .takeIf { build == "Release" }
    inputs.file(apk)
    inputs.files(mpvArchive)
    if (profile != null) inputs.file(profile)
    doLast {
        if (profile != null) {
            val rules = profile.get().asFile.readLines()
            check(rules.any { Regex("[HSP]*Lca/gureet/runnel/.*").matches(it) }) { "The compile profile has no rule for the app" }
            val bytes = ZipFile(apk.get().asFile).use { zip -> zip.getEntry("assets/dexopt/baseline.prof")?.size ?: 0 }
            check(bytes > 0) { "Missing or empty assets/dexopt/baseline.prof" }
            logger.lifecycle("The compile profile: ${rules.size} rules, $bytes bytes")
        }
        val engine = ZipFile(mpvArchive.singleFile).use { zip -> zip.entries().asSequence().map { it.name }.filter { it.endsWith(".so") }.toList() }
        ZipFile(apk.get().asFile).use { zip ->
            for (abi in listOf("arm64-v8a", "armeabi-v7a")) {
                val libs = engine.filter { it.startsWith("jni/$abi/") }.map { it.substringAfterLast('/') }
                check("libmpv.so" in libs && "libplayer.so" in libs) { "No engine for $abi in the archive" }
                for (lib in libs + "libsqliteJni.so") {
                    val path = "lib/$abi/$lib"
                    check((zip.getEntry(path)?.size ?: 0) > 0) { "Missing or empty $path" }
                }
            }
            val methods = zip.entries().asSequence().filter { Regex("classes\\d*\\.dex").matches(it.name) }
                .flatMap { methodsIn(zip.getInputStream(it).readBytes()) }.toSet()
            for (method in calledByName) check(method in methods) { "Missing $method" }
        }
    }
}
