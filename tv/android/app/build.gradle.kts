plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
}

// CI passes the build number; local builds are version 1.
val buildNumber = (System.getenv("RISKWATCH_TV_BUILD") ?: "1").toInt()

android {
    namespace = "app.riskwatch.tv"
    // Compose 1.13 needs API 37.1+ to compile (Coil 3.6 and androidx.core 1.19 need 37).
    compileSdk {
        version = release(37) {
            minorApiLevel = 2
        }
    }

    defaultConfig {
        applicationId = "app.riskwatch.tv"
        // Fire OS 6 (older Fire TV sticks) is Android 7.1.
        minSdk = 25
        targetSdk = 36
        versionCode = buildNumber
        versionName = "1.0.$buildNumber"
    }

    signingConfigs {
        // A release key from CI secrets when they exist; otherwise the
        // committed debug key, so updates install over each other.
        create("release") {
            val store = System.getenv("RISKWATCH_TV_KEYSTORE")
            if (store != null && file(store).exists()) {
                storeFile = file(store)
                storePassword = System.getenv("RISKWATCH_TV_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("RISKWATCH_TV_KEY_ALIAS")
                keyPassword = System.getenv("RISKWATCH_TV_KEY_PASSWORD")
            } else {
                storeFile = rootProject.file("debug.keystore")
                storePassword = "android"
                keyAlias = "androiddebugkey"
                keyPassword = "android"
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = signingConfigs.getByName("release")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
        isCoreLibraryDesugaringEnabled = true
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }
}

dependencies {
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.foundation)
    implementation(libs.compose.ui)
    implementation(libs.tv.material)
    implementation(libs.activity.compose)
    implementation(libs.media3.exoplayer)
    implementation(libs.media3.hls)
    implementation(libs.media3.ui)
    implementation(libs.coil.compose)
    implementation(libs.coil.network)
    implementation(libs.coroutines.android)
    coreLibraryDesugaring(libs.desugar)

    testImplementation(libs.junit)
    testImplementation(libs.json)
}
