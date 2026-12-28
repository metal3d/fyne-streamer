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

    signingConfigs {
        val releaseStoreFile = System.getenv("ANDROID_KEYSTORE_FILE")
        if (!releaseStoreFile.isNullOrEmpty()) {
            create("release") {
                storeFile = file(releaseStoreFile)
                storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("ANDROID_KEY_ALIAS")
                keyPassword = System.getenv("ANDROID_KEY_PASSWORD")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.findByName("release")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
