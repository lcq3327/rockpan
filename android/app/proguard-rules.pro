# 共享规则（RockPanNative / kotlinx.serialization / Media3 HLS & FFmpeg / OkHttp）由 :core/consumer-rules.pro 自动提供

# 保留手机端系统服务与 DocumentsProvider 组件入口
-keep class io.rockpan.app.service.RockPanMediaPlaybackService { *; }
-keep class io.rockpan.app.service.CoreKeepAliveService { *; }
-keep class io.rockpan.app.service.PhotoBackupJobService { *; }
-keep class io.rockpan.app.provider.RockPanDocumentsProvider { *; }

# 保留受控第三方网页登录容器的 JavascriptInterface 方法
-keepclassmembers class io.rockpan.app.LoginWebViewActivity$CaptureJsBridge {
    @android.webkit.JavascriptInterface <methods>;
}

# 保留 zxing-cpp JNI 原生扫码桥接类（Apache-2.0）
-keep class zxingcpp.** { *; }
