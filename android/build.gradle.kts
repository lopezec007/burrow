// Top-level build file: plugin versions come from gradle/libs.versions.toml.
plugins {
    alias(libs.plugins.android.application) apply false
    alias(libs.plugins.android.library) apply false
    alias(libs.plugins.kotlin.android) apply false
    alias(libs.plugins.kotlin.compose) apply false
    alias(libs.plugins.kotlin.serialization) apply false
}

// No Google Play Services, ever: Burrow runs on GrapheneOS, where they are
// absent unless someone installs the sandboxed ones. Nothing here may need
// them, directly or through a library that quietly brings them along, so
// every module's resolved dependencies are looked through and the build
// stops at the first artifact from Google's proprietary side (Play
// Services, Firebase, Play Core, the install referrer, ML Kit, ads).
// androidx.* is AOSP's own and is fine. `./gradlew checkNoPlayServices`
// runs it alone; every build runs it first.
val forbiddenGroups = listOf(
    "com.google.android.gms",
    "com.google.firebase",
    "com.google.android.play",
    "com.google.android.datatransport",
    "com.google.mlkit",
    "com.android.installreferrer",
    "com.android.billingclient",
    "com.google.android.ump",
    "com.huawei.hms",
)

subprojects {
    val check = tasks.register("checkNoPlayServices") {
        group = "verification"
        description = "Fails if any dependency comes from Google Play Services or its kin."
        val found = provider {
            configurations
                .filter { it.isCanBeResolved && it.name.endsWith("RuntimeClasspath") }
                .flatMap { conf ->
                    conf.incoming.resolutionResult.allComponents.mapNotNull { c ->
                        val id = c.moduleVersion ?: return@mapNotNull null
                        if (forbiddenGroups.any { id.group == it || id.group.startsWith("$it.") }) "${id.group}:${id.name}:${id.version} (${conf.name})" else null
                    }
                }
                .distinct()
                .sorted()
        }
        doLast {
            val bad = found.get()
            if (bad.isNotEmpty()) {
                throw GradleException("Google Play Services dependencies are not allowed in Burrow:\n  " + bad.joinToString("\n  "))
            }
        }
    }
    tasks.matching { it.name == "preBuild" }.configureEach { dependsOn(check) }
}
