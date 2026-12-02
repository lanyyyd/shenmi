package com.teatt.pocket.feature.cloud

import android.annotation.SuppressLint
import android.graphics.BitmapFactory
import android.graphics.Color as AndroidColor
import android.util.Base64
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowBack
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import coil3.compose.AsyncImage
import com.teatt.pocket.core.CloudGameDto
import com.teatt.pocket.core.CookieDto
import com.teatt.pocket.ui.BrandPink
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive

/**
 * 抖音二维码登录：WebView 在后台加载真实抖音登录页，把页面里的二维码取出来
 * 直接显示在弹窗中；轮询到 sessionid 后自动收割 Cookie。
 *
 * 思路与 Kounva/TikTokcn-AutoSpark 一致：二维码来自 #animate_qrcode_container img，
 * 登录态以页面真实 Cookie 为准，不用服务端猜。
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun QrCaptureView(
    game: CloudGameDto,
    onCancel: () -> Unit,
    onHarvest: (List<CookieDto>, String) -> Unit
) {
    var webView by remember { mutableStateOf<WebView?>(null) }
    var qrSrc by remember { mutableStateOf("") }
    var status by remember { mutableStateOf("正在打开抖音登录页…") }
    var harvested by remember { mutableStateOf(false) }

    val startUrl = if (game.url.contains("douyin", ignoreCase = true)) {
        // 统一走 www，避免 apex 域写入的 Cookie 在主站带不上。
        "https://www.douyin.com/"
    } else {
        game.url.trim().ifBlank { "https://www.douyin.com/" }
    }
    val domains = CookieHarvester.domainsFor(game.key, startUrl)

    BackHandler { onCancel() }

    LaunchedEffect(Unit) {
        while (isActive) {
            delay(1500)
            val view = webView ?: continue

            val cookie = runCatching {
                val manager = CookieManager.getInstance()
                manager.getCookie("https://www.douyin.com").orEmpty() + ";" +
                    manager.getCookie("https://douyin.com").orEmpty()
            }.getOrNull().orEmpty()
            val loggedIn = cookie.split(';').any {
                val item = it.trim()
                item.startsWith("sessionid=") && item.substringAfter('=', "").isNotBlank()
            }
            if (loggedIn) {
                if (!harvested) {
                    harvested = true
                    status = "登录成功，正在抓取 Cookie…"
                    onHarvest(CookieHarvester.harvest(domains), "")
                }
                return@LaunchedEffect
            }

            val src = jsString(view.evalJs(DouyinQrScript))
            if (src.isNotBlank() && src != qrSrc) {
                qrSrc = src
                status = "请用抖音 App 扫码登录"
            }
        }
    }

    Box(
        Modifier
            .fillMaxSize()
            .background(MaterialTheme.colorScheme.background)
    ) {
        // 真正渲染登录页的 WebView 藏在最底层，只让它跑页面逻辑和写 Cookie。
        AndroidView(
            modifier = Modifier.fillMaxSize().alpha(0.01f),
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
                        userAgentString = userAgentString
                            .replace("Mobile", "")
                            .replace("Android", "")
                    }

                    CookieManager.getInstance().apply {
                        setAcceptCookie(true)
                        setAcceptThirdPartyCookies(web, true)
                    }

                    webChromeClient = WebChromeClient()
                    webViewClient = object : WebViewClient() {
                        override fun onPageFinished(view: WebView, url: String?) {
                            super.onPageFinished(view, url)
                            // 首页不一定自动弹登录框，点一下登录入口再取二维码。
                            runCatching { view.evaluateJavascript(DouyinClickLoginScript, null) }
                        }

                        override fun shouldOverrideUrlLoading(
                            view: WebView,
                            request: WebResourceRequest
                        ): Boolean {
                            val scheme = request.url.scheme.orEmpty()
                            return scheme != "http" && scheme != "https"
                        }
                    }

                    loadUrl(startUrl)
                    webView = this
                }
            },
            onRelease = { view ->
                // 只落盘 Cookie，不清会话，下次免扫码靠的就是这里。
                CookieManager.getInstance().flush()
                (view.parent as? ViewGroup)?.removeView(view)
                view.stopLoading()
                view.destroy()
            }
        )

        Column(
            Modifier
                .fillMaxSize()
                .background(MaterialTheme.colorScheme.background)
                .statusBarsPadding()
                .navigationBarsPadding()
                .padding(horizontal = 20.dp, vertical = 12.dp)
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically
            ) {
                IconButton(onClick = onCancel) {
                    Icon(Icons.Filled.ArrowBack, contentDescription = "返回")
                }
                Column(Modifier.weight(1f)) {
                    Text(
                        "扫码登录 ${game.name}",
                        fontWeight = FontWeight.SemiBold,
                        fontSize = 16.sp
                    )
                    Text(
                        "二维码登录",
                        fontSize = 11.sp,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                }
                IconButton(onClick = {
                    qrSrc = ""
                    status = "正在刷新二维码…"
                    webView?.reload()
                }) {
                    Icon(Icons.Filled.Refresh, contentDescription = "刷新")
                }
            }

            Spacer(Modifier.weight(1f))

            Box(
                Modifier
                    .fillMaxWidth()
                    .weight(2.2f),
                contentAlignment = Alignment.Center
            ) {
                Box(
                    Modifier
                        .size(286.dp)
                        .background(Color.White, RoundedCornerShape(24.dp))
                        .padding(18.dp),
                    contentAlignment = Alignment.Center
                ) {
                    if (qrSrc.isBlank()) {
                        CircularProgressIndicator(color = BrandPink, strokeWidth = 2.dp)
                    } else {
                        QrImage(qrSrc, Modifier.fillMaxSize())
                    }
                }
            }

            Spacer(Modifier.height(18.dp))
            Text(
                status,
                modifier = Modifier.fillMaxWidth(),
                fontSize = 13.sp,
                textAlign = TextAlign.Center,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
            Spacer(Modifier.weight(1f))
            Text(
                "登录成功后会自动抓取并上传，无需手动点抓取",
                modifier = Modifier.fillMaxWidth(),
                fontSize = 11.sp,
                textAlign = TextAlign.Center,
                color = MaterialTheme.colorScheme.onSurfaceVariant
            )
        }
    }
}

@Composable
private fun QrImage(src: String, modifier: Modifier) {
    val bitmap = remember(src) { decodeDataUri(src) }
    if (bitmap != null) {
        Image(
            bitmap = bitmap.asImageBitmap(),
            contentDescription = "抖音登录二维码",
            modifier = modifier
        )
    } else {
        AsyncImage(
            model = src,
            contentDescription = "抖音登录二维码",
            modifier = modifier
        )
    }
}

private fun decodeDataUri(src: String): android.graphics.Bitmap? {
    val marker = "base64,"
    val index = src.indexOf(marker, ignoreCase = true)
    if (index < 0) return null
    return runCatching {
        val bytes = Base64.decode(src.substring(index + marker.length), Base64.DEFAULT)
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size)
    }.getOrNull()
}

private const val DouyinQrScript = "(function(){" +
    "var i=document.querySelector('#animate_qrcode_container img');" +
    "if(!i){var all=document.querySelectorAll('img');" +
    "for(var k=0;k<all.length;k++){var u=(all[k].currentSrc||all[k].src||'');" +
    "if(u.indexOf('qrcode')>=0||u.indexOf('QRCode')>=0){i=all[k];break;}}}" +
    "return i?(i.currentSrc||i.src||''):'';})()"

private const val DouyinClickLoginScript = "(function(){" +
    "var nodes=document.querySelectorAll('button,a');" +
    "for(var i=0;i<nodes.length;i++){var el=nodes[i],t=(el.innerText||'').trim();" +
    "if((t==='登录'||t==='登录/注册')&&el.offsetParent!==null){el.click();return true;}}" +
    "var p=document.querySelector('#douyin_login_comp_flat_panel p');" +
    "if(p){p.click();return true;}return false;})()"
