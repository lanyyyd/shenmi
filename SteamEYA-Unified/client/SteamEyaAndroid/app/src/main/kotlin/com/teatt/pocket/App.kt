package com.teatt.pocket

import android.annotation.SuppressLint
import android.app.Application
import android.webkit.WebView
import coil3.ImageLoader
import coil3.PlatformContext
import coil3.SingletonImageLoader
import coil3.disk.DiskCache
import coil3.gif.AnimatedImageDecoder
import coil3.gif.GifDecoder
import coil3.network.okhttp.OkHttpNetworkFetcherFactory
import com.teatt.pocket.core.Api
import com.teatt.pocket.core.CloudCredentialStore
import com.teatt.pocket.core.Session
import com.teatt.pocket.feature.wireguard.WgSession
import okhttp3.OkHttpClient
import okio.Path.Companion.toOkioPath

@SuppressLint("StaticFieldLeak")
class App : Application(), SingletonImageLoader.Factory {

    override fun onCreate() {
        super.onCreate()
        instance = this
        if (BuildConfig.DEBUG) {
            // Debug APK can target an actual temporary local server without modifying releases.
            // For emulator tests: run-as com.teatt.pocket.debug sh -c 'echo http://10.0.2.2:PORT > files/local-gateway.txt'
            runCatching { filesDir.resolve("local-gateway.txt").takeIf { it.isFile }?.readText()?.trim() }
                .getOrNull()?.takeIf { it.isNotEmpty() }?.let { runCatching { Api.useLocalGatewayForTests(it) } }
        }
        // 启动即恢复登录态：首帧就要判断进登录页还是主界面
        Session.init(this)
        // 云游戏静默续期用的本机账号密码（Keystore 加密存储）
        CloudCredentialStore.init(this)
        // 「小工具」里 WiFi 账号的登录态（与主账号独立）
        WgSession.init(this)

        if (BuildConfig.DEBUG) {
            WebView.setWebContentsDebuggingEnabled(true)
        }
    }

    /**
     * 图片加载器：
     * 1) 网络层强制把 /uploads 的响应改写成 `Cache-Control: max-age=30d`。
     *    网关原本不带缓存头，Coil 认为每次都过期，冷启动会把整批图重下一遍（≈70MB）。
     * 2) 磁盘缓存固定到 cacheDir/image_cache，上限 256MB，保证跨进程复用。
     */
    private val imageClient: OkHttpClient by lazy {
        OkHttpClient.Builder()
            .addNetworkInterceptor { chain ->
                chain.proceed(chain.request()).newBuilder()
                    .header("Cache-Control", "public, max-age=2592000")
                    .build()
            }
            .build()
    }

    override fun newImageLoader(context: PlatformContext): ImageLoader =
        ImageLoader.Builder(context)
            .components {
                add(OkHttpNetworkFetcherFactory(callFactory = { imageClient }))
                if (android.os.Build.VERSION.SDK_INT >= 28) add(AnimatedImageDecoder.Factory())
                else add(GifDecoder.Factory())
            }
            .diskCache {
                DiskCache.Builder()
                    .directory(context.cacheDir.resolve("image_cache").toOkioPath())
                    .maxSizeBytes(256L * 1024 * 1024)
                    .build()
            }
            .build()

    companion object {
        /** 只持有 Application，不会泄漏 Activity；图片缓存与更新下载要用。 */
        lateinit var instance: App
            private set
    }
}
