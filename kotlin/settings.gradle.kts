pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositories {
        google()
        mavenCentral()
    }
}

rootProject.name = "sh-trail"

include(":sh-trail-core", ":sh-trail-compose", ":sh-trail-ktor")
project(":sh-trail-core").projectDir = file("core")
project(":sh-trail-compose").projectDir = file("compose")
project(":sh-trail-ktor").projectDir = file("ktor")
