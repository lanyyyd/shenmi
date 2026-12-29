plugins {
    alias(libs.plugins.android.application) apply false
    alias(libs.plugins.kotlin.compose) apply false
    alias(libs.plugins.kotlin.serialization) apply false
}

// Robolectric native graphics stores JNI globals per process. Test classes must not
// reuse a native graphics runtime after a different Robolectric sandbox is disposed.
// Keep CI deterministic now that several native Compose screens have regressions.
subprojects {
    tasks.withType<org.gradle.api.tasks.testing.Test>().configureEach {
        forkEvery = 1
        maxParallelForks = 1
    }
}
