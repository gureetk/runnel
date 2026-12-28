// SPDX-License-Identifier: GPL-3.0-or-later
pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
        exclusiveContent {
            forRepository {
                ivy {
                    name = "plasmaLibmpv"
                    url = uri("https://github.com/gureetk/plasma-libmpv/releases/download/")
                    patternLayout {
                        ivy("v[revision]/ivy-[revision].xml")
                        artifact("v[revision]/[module]-[revision].[ext]")
                    }
                    metadataSources { ivyDescriptor() }
                }
            }
            filter { includeModule("ca.gureet.plasma", "libmpv") }
        }
    }
}

rootProject.name = "Runnel"
include(":core", ":tv")
