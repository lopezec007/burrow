pluginManagement {
    repositories {
        google {
            content {
                includeGroupByRegex("com\\.android.*")
                includeGroupByRegex("com\\.google.*")
                includeGroupByRegex("androidx.*")
            }
        }
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
    }
}

rootProject.name = "burrow"
// :app is Burrow itself; :client is the one file another app needs to use
// it (README: "Using Burrow from an app"); :sample is the smallest such app,
// there to try the contract from outside.
include(":app", ":client", ":sample")
