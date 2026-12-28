# Android TV

The Gradle build in `android/` stands on its own. `:core` has no screens. Its Kotlin common source runs on Android and the JVM so that future clients can share it (D43). `:tv` owns Android resources and the launcher activity. The app requires API 26 and carries the two ARM builds of libmpv (D100). There is no player or server connection yet.

## Build and test

Use JDK 21, set `ANDROID_HOME` to an SDK with platform 37.0 and build tools 36.0.0, then run from `android/`:

```
./gradlew :core:jvmTest :tv:lintDebug :tv:testDebugUnitTest :tv:assembleDebug
```

The TV tests use Robolectric on the JVM. They drive focus with key presses and compare the gallery against 1920 × 1080 images at xhdpi. Review both images when changing the UI. These checks cannot establish how the remote, keyboard or native libraries behave on a TV.

The debug APK is `tv/build/outputs/apk/debug/tv-debug.apk`. Android's build tools sign it with the local debug key. CI restores the debug keystore from `ANDROID_DEBUG_KEYSTORE_BASE64` when available and otherwise uses the generated key. Keep keys out of Git. Download and unzip the Android workflow's APK artifact and run `adb install -r tv-debug.apk` with the TV connected. Updating in place requires the same signing key. Uninstalling first removes the app's data. No release key is configured.

## Gallery (debug only)

The launcher opens a sample of the sign-in controls. Use the arrows to move, OK to activate a control and Back to dismiss the dialog. Switch between Paper and Lagoon to check the same controls with each palette. The version line reads the loaded engine's own version. On a TV check that it succeeds, that focus stays visible and that text entry works with the system keyboard. Release builds have no gallery.
