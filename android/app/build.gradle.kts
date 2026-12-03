import java.util.Properties
import java.util.zip.ZipFile

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.android)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

// Release signing: android/keystore.properties (gitignored) names the
// keystore; without it the release APK is left unsigned.
val keystoreProps = Properties().apply {
    val f = rootProject.file("keystore.properties")
    if (f.exists()) f.inputStream().use { load(it) }
}
val hasReleaseKey = keystoreProps.getProperty("storeFile") != null

android {
    namespace = "io.github.lopezec007.burrow"
    compileSdk = 36

    defaultConfig {
        applicationId = "io.github.lopezec007.burrow"
        // As Planner and Tracker: the phones this is for run GrapheneOS on
        // current Android. Target 36 keeps LAN addresses reachable on
        // Android 17 without the local-network permission asked of apps
        // that target it.
        minSdk = 36
        targetSdk = 36
        versionCode = 1
        versionName = "0.1.0"
    }

    signingConfigs {
        if (hasReleaseKey) {
            create("release") {
                storeFile = rootProject.file(keystoreProps.getProperty("storeFile"))
                storePassword = keystoreProps.getProperty("storePassword")
                keyAlias = keystoreProps.getProperty("keyAlias")
                keyPassword = keystoreProps.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        debug {
            // Its own package, so that it installs beside a release build;
            // clients look for either (BurrowContract.PACKAGE_DEBUG).
            applicationIdSuffix = ".debug"
            versionNameSuffix = "-debug"
        }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            if (hasReleaseKey) signingConfig = signingConfigs.getByName("release")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    packaging {
        resources.excludes += "/META-INF/{AL2.0,LGPL2.1}"
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
        freeCompilerArgs.add("-opt-in=kotlin.RequiresOptIn")
    }
}

dependencies {
    implementation(project(":client"))

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)

    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.ui.graphics)
    implementation(libs.androidx.compose.ui.tooling.preview)
    implementation(libs.androidx.compose.foundation)
    implementation(libs.androidx.compose.material3)
    debugImplementation(libs.androidx.compose.ui.tooling)

    implementation(libs.kotlinx.serialization.json)
    implementation(libs.kotlinx.coroutines.android)

    testImplementation(libs.junit)
    testImplementation(libs.okhttp.mockwebserver)
}

// The root build keeps Google Play Services out of the dependencies; this
// looks at what is actually shipped. Libraries that are allowed in
// (androidx, for one) carry the odd constant naming a Play Services
// component for when one is there; R8 drops what Burrow does not use, and
// the release APK is to end up with no mention of them at all. Runs after
// every assembleRelease; `./gradlew :app:checkReleaseApk` alone checks an
// APK already built.
val checkReleaseApk = tasks.register("checkReleaseApk") {
    group = "verification"
    description = "Fails if the release APK's code mentions Google Play Services."
    val apkDir = layout.buildDirectory.dir("outputs/apk/release")
    doLast {
        val needles = listOf("com.google.android.gms", "com/google/android/gms", "com.google.firebase", "com/google/firebase", "com.android.vending")
            .map { it.toByteArray() }
        fun ByteArray.has(needle: ByteArray): Boolean {
            outer@ for (i in 0..size - needle.size) {
                for (j in needle.indices) if (this[i + j] != needle[j]) continue@outer
                return true
            }
            return false
        }
        val apks = apkDir.get().asFile.listFiles { f -> f.extension == "apk" }.orEmpty()
        if (apks.isEmpty()) throw GradleException("No release APK in ${apkDir.get().asFile}: run assembleRelease first")
        for (apk in apks) {
            ZipFile(apk).use { zip ->
                for (entry in zip.entries()) {
                    if (!entry.name.endsWith(".dex")) continue
                    val bytes = zip.getInputStream(entry).readBytes()
                    val found = needles.filter { bytes.has(it) }.map { String(it) }
                    if (found.isNotEmpty()) {
                        throw GradleException("${apk.name}/${entry.name} mentions Google Play Services: ${found.joinToString()}")
                    }
                }
            }
        }
    }
}
tasks.matching { it.name == "assembleRelease" }.configureEach { finalizedBy(checkReleaseApk) }
