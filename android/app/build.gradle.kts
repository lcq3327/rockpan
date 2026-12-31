plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.plugin.serialization")
}

android {
    namespace = "io.rockpan.app"
    compileSdk = 34

    defaultConfig {
        applicationId = "io.rockpan.app"
        minSdk = 26
        targetSdk = 34
        versionCode = 2300
        versionName = "2.30.0"

        ndk {
            // 对齐设计方案 §22.8：由 cmd/rockpan-android -buildmode=c-shared 产出对应 ABI 的 librockpan.so
            abiFilters += listOf("arm64-v8a", "armeabi-v7a", "x86_64")
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
        debug {
            isMinifyEnabled = false
        }
    }

    buildFeatures {
        compose = true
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
            // 仅向手机端 :app 打入纯 Go Root FUSE 守护进程，保持 :tv APK 零增重
            jniLibs.srcDir("src/main/fuseLibs")
        }
    }

    packaging {
        jniLibs {
            // 确保 librockpan_fuse.so 安装后解压至 nativeLibraryDir 具备可执行路径供 su -mm 拉起
            useLegacyPackaging = true
        }
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }
}

dependencies {
    implementation(project(":core"))
    coreLibraryDesugaring("com.android.tools:desugar_jdk_libs:2.0.4")

    val composeBom = platform("androidx.compose:compose-bom:2024.09.03")
    implementation(composeBom)

    implementation("androidx.core:core-ktx:1.13.1")
    implementation("androidx.core:core-splashscreen:1.0.1")
    implementation("androidx.activity:activity-compose:1.9.3")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.6")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.8.6")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.8.6")
    implementation("androidx.navigation:navigation-compose:2.8.3")

    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-graphics")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material3:material3-window-size-class")
    implementation("androidx.compose.material:material-icons-extended")

    implementation("androidx.media3:media3-session:1.3.1")

    // 保留给 LoginWebViewActivity 受控官方网页登录容器
    implementation("androidx.webkit:webkit:1.11.0")

    // 硬件绑定生物识别解锁保险箱（Apache-2.0，仅打入 :app，零 GMS、零泄漏进 :tv）
    implementation("androidx.biometric:biometric:1.1.0")

    // 原生相机实时二维码扫码与喷泉码识别（zxing-cpp Apache-2.0，仅打入 :app，零 GMS、零泄漏进 :tv）
    // 注：zxing-cpp:android:3.2.2 上游 AAR 声明 minCompileSdk=37 + Kotlin 2.4.20 + CameraX 1.6.2，与 compileSdk=34 / AGP 8.5.2 / Kotlin 2.0.20 冲突，
    // 故固定采用兼容 compileSdk=34 且自带 arm64-v8a/armeabi-v7a/x86_64 全 ABI 原生库的 2.3.0，并排除传递 camera-core 保持 CameraX 1.3.4 版本一致。
    implementation("androidx.camera:camera-core:1.3.4")
    implementation("androidx.camera:camera-camera2:1.3.4")
    implementation("androidx.camera:camera-lifecycle:1.3.4")
    implementation("androidx.camera:camera-view:1.3.4")
    implementation("io.github.zxing-cpp:android:2.3.0") {
        exclude(group = "androidx.camera", module = "camera-core")
    }

    debugImplementation("androidx.compose.ui:ui-tooling")

    testImplementation("junit:junit:4.13.2")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.9.0")
}
