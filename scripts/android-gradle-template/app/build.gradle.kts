plugins {
    id("com.android.application")
}

android {
    namespace = "@APP_ID@"
    compileSdk = @COMPILE_SDK@

    defaultConfig {
        applicationId = "@APP_ID@"
        minSdk = @MIN_SDK@
        targetSdk = @TARGET_SDK@
        versionCode = @VERSION_CODE@
        versionName = "@VERSION_NAME@"
    }

    buildTypes {
        release {
            isMinifyEnabled = false
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
