package com.teatt.pocket.feature.cloud

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Color as AndroidColor
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowBack
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import com.teatt.pocket.core.CloudGameDto
import com.teatt.pocket.core.CookieDto
import com.teatt.pocket.ui.BrandPink
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive

/**
 * 云游戏登录抓取页：WebView 里让用户手动登录，登录完点底部按钮，
 * 再从 CookieManager 收割各个域名下的 Cookie。
 *
 * 米哈游云游戏还需要 x-rpc-combo_token 才能判定账号有效 / 查剩余时长，
 * 而它不在 Cookie 里（页面是放在请求头里的），所以要在页面脚本执行前注入钩子，
 * 把 fetch / XHR 上的 x-rpc-combo_token 记下来，抓取时一并取走。
 *
 * 登录页必须先勾选「同意用户协议」，这里顺带注入 AGREE_ONLY_JS 自动勾上，
 * 用户只需要填账号密码。
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun CaptureView(
    game: CloudGameDto,
    onCancel: () -> Unit,
    onHarvest: (List<CookieDto>, String) -> Unit
) {
    var webView by remember { mutableStateOf<WebView?>(null) }
    var progress by remember { mutableStateOf(0) }
    var comboHint by remember { mutableStateOf("") }
    val douyin = isDouyinGame(game)
    // 抖音统一打开 www 首页：桌面版登录框才会默认展示扫码。
    val startUrl = if (douyin) "https://www.douyin.com/" else game.url.ifBlank { "https://ys.mihoyo.com/cloud/" }
    val needCombo = game.key == "genshin" || game.key == "starrail"
    // 手机屏幕按 1024 CSS px 的桌面视口渲染，再整体缩放回来；
    // 否则即使伪装了 UA，响应式页面仍会按手机宽度把扫码入口换成手机号登录。
    val desktopScale = ((LocalConfiguration.current.screenWidthDp / 1024f) * 100)
        .toInt().coerceIn(25, 100)

    BackHandler {
        val view = webView
        if (view != null && view.canGoBack()) view.goBack() else onCancel()
    }

    // 登录后米哈游会停在「正在检测您的账号安全」过渡页：停留 2 秒后直接重新加载云游戏页
    LaunchedEffect(Unit) {
        var hitSince = 0L
        var actionAt = 0L
        var cycles = 0
        while (isActive) {
            delay(1000)
            val view = webView ?: continue
            val hit = runCatching { jsString(view.evalJs(SECURITY_CHECK_JS)) }
                .getOrNull().orEmpty().isNotBlank()
            val now = System.currentTimeMillis()
            if (hit && cycles < 2) {
                if (hitSince == 0L) {
                    hitSince = now
                    comboHint = "检测到账号安全校验，2 秒后重新加载云游戏页"
                }
                if (actionAt == 0L && now - hitSince >= 2_000L) {
                    actionAt = now
                    cycles++
                    view.loadUrl(startUrl)
                    comboHint = "已重新加载云游戏页，等待 5 秒后再点抓取"
                }
            } else if (!hit && hitSince != 0L) {
                hitSince = 0L
                actionAt = 0L
            }
        }
    }

    Column(
        Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
            // 全屏 Dialog 里键盘不会自动压缩窗口，靠 ime inset 把底部按钮顶上来
            .imePadding()
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .statusBarsPadding()
                .padding(start = 6.dp, end = 12.dp, top = 6.dp, bottom = 6.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            IconButton(onClick = onCancel) {
                Icon(Icons.Filled.ArrowBack, contentDescription = "返回")
            }
            Column(Modifier.weight(1f)) {
                Text(
                    "登录 ${game.name}",
                    fontWeight = FontWeight.SemiBold,
                    fontSize = 15.sp,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )
                Text(
                    if (douyin) "已按桌面版加载抖音网页，登录后点底部抓取"
                    else "登录并进入云游戏后，点底部按钮抓取（协议会自动勾选）",
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
            IconButton(onClick = { webView?.reload() }) {
                Icon(Icons.Filled.Refresh, contentDescription = "刷新", Modifier.size(19.dp))
            }
        }

        if (progress in 1..99) {
            LinearProgressIndicator(
                progress = { progress / 100f },
                modifier = Modifier.fillMaxWidth().height(2.dp),
                color = BrandPink
            )
        }

        AndroidView(
            modifier = Modifier.weight(1f),
            factory = { ctx ->
                WebView(ctx).apply {
                val web = this
                    layoutParams = ViewGroup.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.MATCH_PARENT
                    )
                    setBackgroundColor(AndroidColor.WHITE)
                    overScrollMode = WebView.OVER_SCROLL_NEVER

                    with(settings) {
                        javaScriptEnabled = true
                        domStorageEnabled = true
                        databaseEnabled = true
                        useWideViewPort = true
                        loadWithOverviewMode = true
                        setSupportMultipleWindows(false)
                        javaScriptCanOpenWindowsAutomatically = true
                        mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                        setSupportZoom(true)
                        builtInZoomControls = true
                        displayZoomControls = false
                        // 桌面 UA：部分云游戏登录页对移动端 UA 会跳转到下载 App 页。
                        // 抖音必须用和当前 WebView 内核一致的桌面 Chrome UA：
                        // 写死一个比内核新的版本（或带 Edg）会被判定成伪装，登录框退回手机号验证码。
                        userAgentString = if (douyin) {
                            douyinDesktopUserAgent(ctx)
                        } else {
                            userAgentString.replace("Mobile", "").replace("Android", "")
                        }
                    }

                    if (douyin) {
                        // 先按桌面视口缩放，再把 UA-CH / 触摸能力伪装成桌面；
                        // 只改 UA 不改 client hints，抖音仍会走移动端登录分支。
                        setInitialScale(desktopScale)
                    }

                    CookieManager.getInstance().apply {
                        setAcceptCookie(true)
                        setAcceptThirdPartyCookies(web, true)
                    }

                    // 在页面脚本执行前注入，才能拿到登录后第一次云游戏请求里的 combo_token；
                    // AGREE_ONLY_JS 负责自动勾选用户协议（登录页在 iframe 里也能生效）
                    val desktopJs = if (douyin) douyinDesktopJs(desktopScale) else ""
                    val hooked = WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT) &&
                        runCatching {
                            WebViewCompat.addDocumentStartJavaScript(web, COMBO_HOOK_JS, setOf("*"))
                            WebViewCompat.addDocumentStartJavaScript(web, AGREE_ONLY_JS, setOf("*"))
                            if (douyin) {
                                WebViewCompat.addDocumentStartJavaScript(web, desktopJs, setOf("*"))
                            }
                        }.isSuccess

                    webChromeClient = object : WebChromeClient() {
                        override fun onProgressChanged(view: WebView?, newProgress: Int) {
                            progress = newProgress
                        }
                    }

                    webViewClient = object : WebViewClient() {
                        override fun onPageStarted(view: WebView, url: String?, favicon: android.graphics.Bitmap?) {
                            super.onPageStarted(view, url, favicon)
                            // 老版本 WebView 不支持 document-start 时的降级：每次导航都补注一次
                            if (!hooked) {
                                runCatching { view.evaluateJavascript(COMBO_HOOK_JS, null) }
                                runCatching { view.evaluateJavascript(AGREE_ONLY_JS, null) }
                                if (douyin) runCatching { view.evaluateJavascript(desktopJs, null) }
                            }
                        }

                        override fun onPageFinished(view: WebView, url: String?) {
                            super.onPageFinished(view, url)
                            if (douyin) {
                                // 部分页面会在 hydration 时重写 meta viewport，加载完再压一次。
                                runCatching { view.evaluateJavascript(desktopJs, null) }
                                runCatching {
                                    view.evaluateJavascript(
                                        "window.dispatchEvent(new Event('resize'));true;", null
                                    )
                                }
                            }
                        }

                        override fun shouldOverrideUrlLoading(
                            view: WebView,
                            request: WebResourceRequest
                        ): Boolean {
                            // 登录链路会跳多个域名，全部留在 WebView 内，否则会丢 cookie
                            val scheme = request.url.scheme.orEmpty()
                            return scheme != "http" && scheme != "https"
                        }
                    }

                    loadUrl(startUrl)
                    webView = this
                }
            },
            onRelease = { view ->
                // 只落盘，绝对不要清 Cookie：清了会重置设备信任，下次登录又要验证码
                CookieManager.getInstance().flush()
                (view.parent as? ViewGroup)?.removeView(view)
                view.stopLoading()
                view.destroy()
            }
        )

        Column(
            Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(horizontal = 16.dp, vertical = 10.dp)
        ) {
            if (comboHint.isNotBlank()) {
                Text(
                    comboHint,
                    fontSize = 12.sp,
                    color = MaterialTheme.colorScheme.error,
                    modifier = Modifier.padding(bottom = 8.dp)
                )
            }
            Box(
                Modifier
                    .fillMaxWidth()
                    .height(50.dp)
                    .background(BrandPink, RoundedCornerShape(16.dp))
                    .padding(0.dp),
                contentAlignment = Alignment.Center
            ) {
                TextButton(
                    onClick = {
                        val domains = CookieHarvester.domainsFor(game.key, startUrl).toMutableList()
                        val view = webView
                        if (douyin) {
                            // 当前页可能是带 path 的登录/云游戏页，按它的 URL 再抓一次，
                            // 补上 Path 限定或某个子域 host-only 的 Cookie。
                            view?.url?.takeIf {
                                it.startsWith("http") && it.contains("douyin", ignoreCase = true)
                            }?.let { if (it !in domains) domains.add(it) }
                        }
                        if (view == null) {
                            val cookies = CookieHarvester.harvest(domains)
                            if (douyin) {
                                DouyinAuth.check(cookies)?.let {
                                    comboHint = it
                                    return@TextButton
                                }
                            }
                            onHarvest(cookies, "")
                            return@TextButton
                        }
                        val cookies = CookieHarvester.harvest(domains)
                        if (douyin) {
                            // 先按 DouyinDataReview 的口径确认登录票据，没登录就别上传空 Cookie。
                            DouyinAuth.check(cookies)?.let {
                                comboHint = it
                                return@TextButton
                            }
                        }
                        // 先向页面要 combo_token，再连 Cookie 一起交给上传流程
                        view.evaluateJavascript(COMBO_READ_JS) { raw ->
                            val combo = jsString(raw)
                            if (needCombo && combo.isBlank()) {
                                comboHint = "还没抓到云游戏凭证（combo_token）。可以尝试点击返回，重新进入抓取，" +
                                    "然后重新点击下方抓取按钮。"
                            } else {
                                comboHint = ""
                                onHarvest(cookies, combo)
                            }
                        }
                    },
                    modifier = Modifier.fillMaxSize()
                ) {
                    Text("我已登录完成，抓取", color = Color.White, fontWeight = FontWeight.SemiBold)
                }
            }
            Spacer(Modifier.height(6.dp))
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.Center
            ) {
                Text(
                    "抓取只读取 Cookie，账号密码不会离开这台手机",
                    fontSize = 11.sp,
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        }
    }
}

/**
 * 抖音登录页必须用「和当前 WebView 内核同版本」的桌面 Chrome UA。
 * 写死更高版本、带 Edg、或保留 wv/Version 后缀，都会被抖音判成伪装而退回手机号登录。
 * 口径参考 DouyinDataReview 的 AndroidProof：先从默认 UA 里取 Chrome 版本，再拼桌面 UA。
 */
private fun douyinDesktopUserAgent(context: Context): String {
    val defaultUa = runCatching { WebSettings.getDefaultUserAgent(context) }.getOrDefault("")
    val chrome = Regex("Chrome/([0-9.]+)").find(defaultUa)?.groupValues?.get(1)
        ?: "131.0.0.0"
    return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) " +
        "Chrome/$chrome Safari/537.36"
}

/**
 * 抖音桌面化脚本：document-start 注入，尽量赶在登录组件初始化之前。
 *  - 把 viewport 固定成 1024 CSS px 的桌面宽度；
 *  - 把 maxTouchPoints / platform / userAgentData 伪装成桌面；
 *  - 把 pointer/hover 媒体查询伪装成鼠标设备。
 * 只改 JS 侧，不改请求头；抖音的登录分支是前端判断，这套足够让它默认显示扫码。
 */
private fun douyinDesktopJs(scalePercent: Int): String {
    val scale = scalePercent / 100.0
    return """
(function () {
  var scale = $scale;
  function setGet(obj, proto, prop, value) {
    try {
      Object.defineProperty(obj, prop, {get: function () { return value; }, configurable: true});
    } catch (e) {
      try {
        Object.defineProperty(proto, prop, {get: function () { return value; }, configurable: true});
      } catch (e2) {}
    }
  }
  setGet(navigator, Navigator.prototype, 'maxTouchPoints', 0);
  setGet(navigator, Navigator.prototype, 'platform', 'Linux x86_64');
  try {
    var brands = (navigator.userAgentData && navigator.userAgentData.brands) || [];
    var uaData = {
      mobile: false,
      platform: 'Linux',
      brands: brands,
      getHighEntropyValues: function () {
        return Promise.resolve({
          platform: 'Linux', platformVersion: '', architecture: 'x86',
          model: '', uaFullVersion: ''
        });
      }
    };
    try {
      Object.defineProperty(navigator, 'userAgentData', {get: function () { return uaData; }, configurable: true});
    } catch (e) {
      try {
        Object.defineProperty(Navigator.prototype, 'userAgentData', {get: function () { return uaData; }, configurable: true});
      } catch (e2) {}
    }
  } catch (e) {}
  try {
    var orig = window.matchMedia;
    window.matchMedia = function (q) {
      if (/pointer|hover/i.test(q)) {
        var off = /none|coarse/i.test(q);
        return {
          matches: !off, media: q, onchange: null,
          addListener: function () {}, removeListener: function () {},
          addEventListener: function () {}, removeEventListener: function () {},
          dispatchEvent: function () { return false; }
        };
      }
      return orig.call(window, q);
    };
  } catch (e) {}
  try { delete window.ontouchstart; } catch (e) {}
  setGet(screen, Screen.prototype, 'width', 1920);
  setGet(screen, Screen.prototype, 'height', 1080);
  setGet(screen, Screen.prototype, 'availWidth', 1920);
  setGet(screen, Screen.prototype, 'availHeight', 1080);
  setGet(window, Window.prototype, 'outerWidth', 1280);
  setGet(window, Window.prototype, 'outerHeight', 800);
  // 登录组件常直接读 innerWidth / clientWidth 判断桌面还是手机，光改 meta viewport 不够。
  setGet(window, Window.prototype, 'innerWidth', 1024);
  try {
    var de = document.documentElement;
    if (de) {
      Object.defineProperty(de, 'clientWidth', {get: function () { return 1024; }, configurable: true});
    }
  } catch (e) {}
  try { delete window.orientation; } catch (e) {}
  try {
    var vp = document.querySelector('meta[name="viewport"]');
    if (!vp) {
      vp = document.createElement('meta');
      vp.setAttribute('name', 'viewport');
      (document.head || document.documentElement).appendChild(vp);
    }
    vp.setAttribute('content',
      'width=1024, initial-scale=' + scale + ', maximum-scale=5.0, user-scalable=yes');
  } catch (e) {}
})();
""".trimIndent()
}
