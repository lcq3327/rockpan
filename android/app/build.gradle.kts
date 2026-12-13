plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "io.rockpan.app"
    compileSdk = 34

    defaultConfig {
        applicationId = "io.rockpan.app"
        minSdk = 26
        targetSdk = 34
        versionCode = 221
        versionName = "2.2.1"

        ndk {
            // 对齐设计方案 §22.8：由 cmd/rockpan-android -buildmode=c-shared 产出对应 ABI 的 librockpan.so
            abiFilters += listOf("arm64-v8a", "armeabi-v7a", "x86_64")
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
        debug {
            isMinifyEnabled = false
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    sourceSets {
        getByName("main") {
            jniLibs.srcDirs("src/main/jniLibs")
        }
    }
}

dependencies {
    implementation("androidx.webkit:webkit:1.11.0")
}
