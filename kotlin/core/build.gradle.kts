import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    alias(libs.plugins.kotlin.multiplatform)
    `maven-publish`
}

// Nothing but the standard library. Android consumes the jvm artifact, the
// code is java.net and java.util.concurrent and needs nothing Android-specific.
kotlin {
    explicitApi()

    jvm { compilerOptions.jvmTarget = JvmTarget.JVM_11 }

    sourceSets {
        commonTest.dependencies { implementation(kotlin("test")) }
    }
}
