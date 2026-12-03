// The smallest app that uses Burrow: it asks who is signed in, sends the
// user to be let in, and calls its server with the token it is given. It is
// here to try the contract from outside (another package, another process),
// and as the example to copy from. It is not released.
plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.android)
}

android {
    namespace = "io.github.lopezec007.burrow.sample"
    compileSdk = 36

    defaultConfig {
        applicationId = "io.github.lopezec007.burrow.sample"
        minSdk = 36
        targetSdk = 36
        versionCode = 1
        versionName = "1"
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

dependencies {
    implementation(project(":client"))
}
