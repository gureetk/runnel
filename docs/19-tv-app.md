# Android TV

The Gradle build in `android/` stands on its own. `:core` has no screens. Its Kotlin common source runs on Android and the JVM so that future clients can share it (D43). `:tv` owns Android resources and the launcher activity. The app requires API 26 and carries the two ARM builds of libmpv (D100). There is no player or server connection yet.

## Build and test

Use JDK 21, set `ANDROID_HOME` to an SDK with platform 37.2 and build tools 36.0.0, then run from `android/`:

```
./gradlew :core:jvmTest :tv:lintDebug :tv:testDebugUnitTest :tv:checkDebugApk :tv:compileReleaseKotlin
```

`checkDebugApk` assembles the debug APK, then checks for the engine and JNI bridge under both `arm64-v8a` and `armeabi-v7a`. The build verifies the SHA-256 of the [release AAR](https://github.com/gureetk/plasma-libmpv/releases/tag/v0.42.0-plasma.1) before packaging. When updating it, check the new release digest and change the pin and digest together.

The TV tests use Robolectric on the JVM. They drive focus with key presses and compare the gallery against 1920 × 1080 images at xhdpi. Review both images when changing the UI. These checks cannot establish how the remote, keyboard or native libraries behave on a TV.

The debug APK is `tv/build/outputs/apk/debug/tv-debug.apk`. Android's build tools sign it with the local debug key. CI restores the debug keystore from `ANDROID_DEBUG_KEYSTORE_BASE64` when available and otherwise uses the generated key. Keep keys out of Git. Download and unzip the Android workflow's APK artifact and run `adb install -r tv-debug.apk` with the TV connected. Updating in place requires the same signing key. Uninstalling first removes the app's data. No release key is configured.

## Gallery (debug only)

The launcher opens a sample of the sign-in controls. Use the arrows to move, OK to activate a control and Back to dismiss the dialog. Switch between Paper and Lagoon to check the same controls with each palette. The version line reads the loaded engine's own version. On a TV check that it succeeds, that focus stays visible and that text entry works with the system keyboard. Release builds have no gallery.

## Drawing and comparing the gallery

At xhdpi one dp is two pixels. Content starts 48 dp from either side and 27 dp from the top and bottom. Focused buttons and list items use the focus fill and contrasting text and icons without moving. The field gets a 4 dp border, and OK starts editing. The dialog starts on Cancel.

The three Figtree files are static instances at weights 400, 500 and 600 of [Google Fonts' variable TTF](https://github.com/google/fonts/tree/main/ofl/figtree). Its OFL travels with the APK. Times and codes use the font's tabular figures.

For an intentional change run `RECORD_GALLERY=1 ./gradlew :tv:testDebugUnitTest --rerun` and review the changes in `tv/src/testDebug/screenshots/`. A normal run compares the pixels and leaves its own images in `tv/build/screenshots/`. The tests render the composable with sample data and skip the native probe.
