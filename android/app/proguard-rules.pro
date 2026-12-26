# 保留 JNI 原生桥接类不被混淆裁剪
-keep class io.rockpan.app.core.RockPanNative { *; }

# 保留系统服务与 DocumentsProvider 组件入口
-keep class io.rockpan.app.service.RockPanMediaPlaybackService { *; }
-keep class io.rockpan.app.service.CoreKeepAliveService { *; }
-keep class io.rockpan.app.service.PhotoBackupJobService { *; }
-keep class io.rockpan.app.provider.RockPanDocumentsProvider { *; }

# 保留受控第三方网页登录容器的 JavascriptInterface 方法
-keepclassmembers class io.rockpan.app.LoginWebViewActivity$CaptureJsBridge {
    @android.webkit.JavascriptInterface <methods>;
}

# kotlinx.serialization 生成的序列化器与数据模型
-keepattributes *Annotation*, InnerClasses, Signature, RuntimeVisibleAnnotations, AnnotationDefault
-dontnote kotlinx.serialization.AnnotationsKt
-keepclassmembers class kotlinx.serialization.json.** {
    *** Companion;
}
-keepclasseswithmembers class kotlinx.serialization.json.** {
    kotlinx.serialization.KSerializer serializer(...);
}
-keep,includedescriptorclasses class io.rockpan.app.data.model.**$$serializer { *; }
-keepclassmembers class io.rockpan.app.data.model.** {
    *** Companion;
}
-keepclasseswithmembers class io.rockpan.app.data.model.** {
    kotlinx.serialization.KSerializer serializer(...);
}

# Media3 HLS 与 Jellyfin FFmpeg 软解扩展保留规则
-keep class androidx.media3.exoplayer.hls.** { *; }
-keep class androidx.media3.decoder.ffmpeg.** { *; }
-dontwarn androidx.media3.decoder.ffmpeg.**
-dontwarn org.jellyfin.media3.**

# OkHttp / Okio / 常见可选 TLS 实现告警抑制
-dontwarn okhttp3.**
-dontwarn okio.**
-dontwarn org.conscrypt.**
-dontwarn org.bouncycastle.**
-dontwarn org.openjsse.**
