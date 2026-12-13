package com.teatt.pocket.feature.cloud

import android.net.Uri
import android.webkit.CookieManager
import com.teatt.pocket.core.CookieDto

/**
 * 从 WebView 的 CookieManager 收割登录态。
 *
 * 必须逐个域名去问：`getCookie(url)` 只返回匹配该 URL 的 cookie，
 * passport 域的票据不会出现在游戏域名上，只问一个域名会漏掉关键项。
 * 同一个名字以先出现的为准（列表前面的域名更"主"）。
 */
object CookieHarvester {

    private val MI_HOYO = listOf(
        "https://ys.mihoyo.com",
        "https://sr.mihoyo.com",
        "https://user.mihoyo.com",
        "https://api-takumi.mihoyo.com",
        "https://passport-api.mihoyo.com",
        "https://mihoyo.com"
    )

    private val WANMEI = listOf(
        "https://yh.wanmei.com",
        "https://wanmei.com"
    )

    private val BILI = listOf(
        "https://www.bilibili.com",
        "https://passport.bilibili.com",
        "https://api.bilibili.com"
    )

    /** 抖音登录票据分散在 www / passport / 裸域 / 直播和 IM 域，逐个问一遍才不会漏 sessionid。 */
    private val DOUYIN = listOf(
        "https://www.douyin.com",
        "https://douyin.com",
        "https://passport.douyin.com",
        "https://www.douyin.com/passport",
        "https://cloudgame.douyin.com",
        "https://sso.douyin.com",
        "https://webcast.douyin.com",
        "https://live.douyin.com",
        "https://m.douyin.com",
        "https://www-hj.douyin.com",
        "https://imapi.douyin.com"
    )

    /** Cookie 名和值里出现这些字符时 WebView / 服务端都会静默丢弃，抓了也没用。 */
    private val COOKIE_NAME = Regex("^[!#$%&'*+.^_`|~\\w-]+$")

    /** 按游戏挑要遍历的域名；自定义游戏用它自己的地址推父域。 */
    fun domainsFor(game: String, url: String): List<String> = when (game) {
        "genshin", "starrail" -> MI_HOYO
        "yihuan" -> WANMEI
        "bilibili" -> BILI
        else -> {
            val host = runCatching { Uri.parse(url).host }.getOrNull().orEmpty()
            if (host.contains("douyin", ignoreCase = true)) {
                DOUYIN
            } else if (host.isBlank()) {
                emptyList()
            } else {
                val parts = host.split(".")
                val root = if (parts.size >= 2) parts.takeLast(2).joinToString(".") else host
                listOf("https://$host", "https://$root")
            }
        }
    }

    fun harvest(domains: List<String>): List<CookieDto> {
        val manager = CookieManager.getInstance()
        val collected = LinkedHashMap<String, CookieDto>()

        domains.forEach { domainUrl ->
            val raw = runCatching { manager.getCookie(domainUrl) }.getOrNull()
            if (raw.isNullOrBlank()) return@forEach
            val host = runCatching { Uri.parse(domainUrl).host }.getOrNull().orEmpty()
            // CookieManager 只能按 URL 问，拿不到 Cookie 的真实 domain；
            // 抖音统一记成 .douyin.com，和电脑端 CDP 抓到的域保持一致，
            // 避免 www/passport/cloudgame 各自一组、上号时带不全。
            val cookieDomain = if (host == "douyin.com" || host.endsWith(".douyin.com")) {
                ".douyin.com"
            } else {
                host
            }

            raw.split(";").forEach { pair ->
                val index = pair.indexOf('=')
                if (index <= 0) return@forEach
                val name = pair.substring(0, index).trim()
                val value = pair.substring(index + 1).trim()
                if (name.isEmpty() || value.isEmpty()) return@forEach
                if (!COOKIE_NAME.matches(name)) return@forEach
                if (value.any { it == ';' || it == '\r' || it == '\n' }) return@forEach
                collected.putIfAbsent(name, CookieDto(name = name, value = value, domain = cookieDomain, path = "/"))
            }
        }

        return collected.values.toList()
    }

    /** 粘贴导入：把 "k=v; k2=v2" 解析成服务端要的数组。 */
    fun parse(raw: String, host: String = ""): List<CookieDto> {
        val collected = LinkedHashMap<String, CookieDto>()
        raw.replace("\n", ";").split(";").forEach { pair ->
            val index = pair.indexOf('=')
            if (index <= 0) return@forEach
            val name = pair.substring(0, index).trim()
            val value = pair.substring(index + 1).trim()
            if (name.isEmpty() || value.isEmpty()) return@forEach
            collected[name] = CookieDto(name = name, value = value, domain = host, path = "/")
        }
        return collected.values.toList()
    }

    /** 决定登录态的 Cookie：换号上号前必须清掉旧值。 */
    private val AUTH_COOKIE_NAMES = listOf(
        "stoken", "stoken_v2", "ltoken", "ltoken_v2",
        "cookie_token", "cookie_token_v2",
        "account_id", "account_id_v2", "account_mid_v2",
        "ltuid", "ltuid_v2", "ltmid_v2", "mid",
        "login_ticket", "login_ticket_token", "login_uid"
    )

    /**
     * 把服务端下发的 Cookie 写回 WebView（云游戏上号用）。
     *
     * 收割时拿到的 domain 是"当时查询的域名"，不是 cookie 的真实域，直接按它写会漏掉
     * passport / 游戏域。统一按游戏根域写（mihoyo.com / wanmei.com / bilibili.com），
     * 和真实站点一样让子域共享，登录态才完整。
     *
     * 写入前先删掉旧账号残留的登录 Cookie：CookieManager 按「名字 + 域名 + 路径」存，
     * 以前在 sr.mihoyo.com 等具体域名下存过的同名旧值会盖过新注入的 .mihoyo.com 值，
     * 表现就是必须手动清一次 Cookie 才能上号（电脑端同一个问题已在上号前清 profile）。
     * 只删登录相关的 Cookie，不影响网页 tab 的会话。
     */
    fun inject(game: String, url: String, cookies: List<CookieDto>) {
        if (cookies.isEmpty()) return
        val root = when (game) {
            "genshin", "starrail" -> "mihoyo.com"
            "yihuan" -> "wanmei.com"
            "bilibili" -> "bilibili.com"
            else -> runCatching { Uri.parse(url).host }.getOrNull().orEmpty()
                .split(".").takeLast(2).joinToString(".")
        }
        if (root.isBlank() || !root.contains(".")) return

        val manager = CookieManager.getInstance()
        manager.setAcceptCookie(true)
        val origin = "https://$root/"
        // 每个具体域名删一次（清掉 host-only 的旧值），再按根域删一次（清掉 domain 级旧值）
        val hosts = domainsFor(game, url).ifEmpty { listOf(origin) }
        // 抖音换号时旧账号可能留下这次没抓到的 Cookie 名（例如某个子域独有的票据），
        // 只删「本次要写入的名字」会漏掉它们。先把抖音域下现有 Cookie 名全部读出来一起删，
        // 等价于电脑端上号前的 profile 清理；其它游戏仍只删登录相关项。
        val existing = if (root == "douyin.com") {
            hosts.flatMap { host ->
                runCatching { manager.getCookie(host) }.getOrNull()
                    ?.split(";")
                    ?.mapNotNull { it.substringBefore("=").trim().takeIf(String::isNotEmpty) }
                    ?: emptyList()
            }
        } else {
            emptyList()
        }
        // 已知登录 Cookie + 本次要写入的 Cookie 名（异环/B站等非米哈游站点靠后半部分覆盖）
        val names = (AUTH_COOKIE_NAMES + cookies.map { it.name } + existing)
            .filter { it.isNotBlank() }
            .distinct()
        hosts.forEach { host ->
            // 删除时路径要和旧 Cookie 对得上：/passport 下存的旧值用 path=/ 删不掉，
            // 它会以更具体的路径盖过新写入的根路径 Cookie。
            val path = Uri.parse(host).path?.takeIf { it.isNotBlank() } ?: "/"
            names.forEach { name ->
                runCatching {
                    manager.setCookie(host, "$name=deleted; Max-Age=0; path=$path")
                    manager.setCookie(host, "$name=deleted; Max-Age=0; domain=.$root; path=$path")
                }
            }
        }
        cookies.forEach { c ->
            if (c.name.isBlank() || c.value.isBlank()) return@forEach
            runCatching {
                manager.setCookie(origin, "${c.name}=${c.value}; domain=.$root; path=/")
            }
        }
        manager.flush()
    }
}

/**
 * 抖音登录态判断，口径和 DouyinDataReview 的 sessionCookies() 对齐：
 *  - 登录票据认 sessionid / sessionid_ss / sid_tt / sid_guard 任意一个；
 *  - 能解析 sid_guard 时按「创建时间 + 有效秒数」判断过期；
 *  - 其它平台的 Cookie 不参与这套判断。
 */
object DouyinAuth {

    private val LOGIN_NAMES = setOf("sessionid", "sessionid_ss", "sid_tt", "sid_guard")

    fun hasLogin(cookies: List<CookieDto>): Boolean =
        cookies.any { it.name.lowercase() in LOGIN_NAMES && it.value.isNotBlank() }

    /** sid_guard 形如 hash|创建时间戳|有效秒数|到期字符串；解析不了返回 0。 */
    fun expiresAt(cookies: List<CookieDto>): Long {
        val raw = cookies.firstOrNull { it.name == "sid_guard" }?.value
            ?.replace("%7C", "|", ignoreCase = true)
            ?: return 0L
        val parts = raw.split("|")
        if (parts.size < 3) return 0L
        val created = parts[1].toLongOrNull() ?: return 0L
        val ttl = parts[2].toDoubleOrNull()?.toLong() ?: return 0L
        if (created <= 0L || ttl <= 0L) return 0L
        return (created + ttl) * 1000L
    }

    fun isExpired(cookies: List<CookieDto>, now: Long = System.currentTimeMillis()): Boolean {
        val expiresAt = expiresAt(cookies)
        return expiresAt > 0L && now >= expiresAt
    }

    /** 返回 null 表示可以上传；否则是给用户看的原因。 */
    fun check(cookies: List<CookieDto>): String? {
        if (!hasLogin(cookies)) {
            return "没检测到抖音登录状态，请先在页面完成登录（扫码 / 验证码 / 密码均可）"
        }
        if (isExpired(cookies)) {
            return "抖音登录凭证已过期，请重新登录后再抓取"
        }
        return null
    }
}
