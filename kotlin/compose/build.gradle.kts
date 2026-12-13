import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    alias(libs.plugins.kotlin.multiplatform)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.compose)
    alias(libs.plugins.android.library)
    `maven-publish`
}

kotlin {
    explicitApi()

    android {
        namespace = "com.griffinwebnet.shtrail.compose"
        compileSdk = 37
        minSdk = 24
        compilerOptions.jvmTarget = JvmTarget.JVM_11
        withHostTest { isIncludeAndroidResources = true }
    }

    jvm { compilerOptions.jvmTarget = JvmTarget.JVM_11 }

    sourceSets {
        commonMain.dependencies {
            api(project(":sh-trail-core"))
            implementation(libs.compose.runtime)
            implementation(libs.compose.ui)
            implementation(libs.compose.foundation)
        }
        getByName("androidHostTest").dependencies {
            implementation(kotlin("test"))
            implementation(libs.androidx.material3)
            implementation(libs.androidx.uiTest.junit4)
            implementation(libs.androidx.uiTest.manifest)
            implementation(libs.robolectric)
        }
        jvmTest.dependencies {
            implementation(kotlin("test"))
            implementation(compose.desktop.currentOs)
        }
    }
}
