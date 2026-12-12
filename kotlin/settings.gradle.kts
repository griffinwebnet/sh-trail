pluginManagement {
    repositories {
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositories { mavenCentral() }
}

rootProject.name = "sh-trail"

include(":sh-trail-core", ":sh-trail-ktor")
project(":sh-trail-core").projectDir = file("core")
project(":sh-trail-ktor").projectDir = file("ktor")
