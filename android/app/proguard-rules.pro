# 保留 JNI 原生桥接类与 WebView JavascriptInterface 方法不被混淆裁剪
-keep class io.rockpan.app.core.RockPanNative { *; }
-keepclassmembers class io.rockpan.app.MainActivity$AndroidJsBridge {
    @android.webkit.JavascriptInterface <methods>;
}
