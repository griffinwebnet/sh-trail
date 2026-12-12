plugins {
    alias(libs.plugins.kotlin.multiplatform) apply false
    alias(libs.plugins.kotlin.compose) apply false
    alias(libs.plugins.compose) apply false
    alias(libs.plugins.android.library) apply false
}

subprojects {
    group = "com.github.griffinwebnet.sh-trail"
    version = "0.2.1"
}
