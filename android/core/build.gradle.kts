plugins {
    id("com.android.library")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.serialization")
}

android {
    namespace = "io.rockpan.core"
    compileSdk = 34

    defaultConfig {
        minSdk = 26
        consumerProguardFiles("consumer-rules.pro")
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
        isCoreLibraryDesugaringEnabled = true
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    sourceSets {
        getByName("main") {
            // 复用 tools/release --build-android-so 默认输出路径，避免重复编出多份 librockpan.so
            jniLibs.srcDirs("../app/src/main/jniLibs")
        }
    }
}

dependencies {
    coreLibraryDesugaring("com.android.tools:desugar_jdk_libs:2.0.4")

    api("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.9.0")
    api("org.jetbrains.kotlinx:kotlinx-serialization-json:1.7.3")
    api("com.squareup.okhttp3:okhttp:4.12.0")

    api("io.coil-kt.coil3:coil-compose:3.0.4")
    api("io.coil-kt.coil3:coil-network-okhttp:3.0.4")

    api("androidx.media3:media3-exoplayer:1.3.1")
    api("androidx.media3:media3-exoplayer-hls:1.3.1")
    api("androidx.media3:media3-ui:1.3.1")
    api("androidx.media3:media3-datasource-okhttp:1.3.1")
    api("org.jellyfin.media3:media3-ffmpeg-decoder:1.3.1+2")

    testImplementation("junit:junit:4.13.2")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.9.0")
}
