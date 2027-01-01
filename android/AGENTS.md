# Android

Read [CLAUDE.md](../CLAUDE.md) and [the TV document](../docs/19-tv-app.md) first. Follow the repository's branch, authorship, privacy and pre-push checks. Use SPDX GPL-3.0-or-later headers in each source file's comment style.

- From here with JDK 21, Android SDK 37.2 and build tools 36.0.0, run `./gradlew :core:jvmTest :tv:lintDebug :tv:testDebugUnitTest :tv:checkDebugApk :tv:compileReleaseKotlin`. Keep keystores and local SDK paths out of Git.
- Keep UI out of core, Android APIs out of common code and logic testable on the JVM. Check CONTRIBUTING.md for outside changes that could ship on iOS.
- Record dependencies before adding them (D105). Check stable releases and platform behaviour in official documentation. Keep libmpv pinned and verified, API 26 and both ARM ABIs. The hardware checks still decide when stage 6 is done (D104, D111). Follow D61 on every API change.
- Update docs/19-tv-app.md as screens change. Keep design sources private (D55). Use invented data and 192.0.2.x addresses. Never include personal setups.
- Check both themes at 1920 × 1080, xhdpi. Inset controls from the screen by at least 48 dp horizontally and 27 dp vertically. Use string resources. Every action must work with arrows, OK and Back. Use the solid focus fill and on-focus content for buttons and list items, with no inner line. Avoid blur, parallax, unnecessary overdraw and extra animation.
- Keep the gallery debug-only. Separate JVM evidence from checks on a TV. Never claim a device result from a screenshot test.
