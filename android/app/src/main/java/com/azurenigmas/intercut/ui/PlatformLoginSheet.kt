package com.azurenigmas.intercut.ui

import android.annotation.SuppressLint
import android.content.Context
import android.view.Gravity
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.webkit.ProfileStore
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import com.azurenigmas.intercut.design.ColorPalette
import com.azurenigmas.intercut.design.Haptics
import com.azurenigmas.intercut.design.IconName
import com.azurenigmas.intercut.design.Metrics
import com.azurenigmas.intercut.design.StrokeIconDrawable
import com.azurenigmas.intercut.design.Typography
import com.azurenigmas.intercut.engine.Platform

/**
 * Rounded 92% mobile web login sheet using Android System WebView.
 * Replaces desktop QR-scan cropping with native mobile login & app-auth flow.
 */
class PlatformLoginSheet(
    context: Context,
    private val onLoginDetected: (Platform) -> Unit,
) : PhysicalSheetHost(context, halfRatio = 0.92f, fullRatio = 0.92f, twoDetents = false) {

    private val body = LinearLayout(context)
    private val titleView = TextView(context)
    private val refreshIcon = StrokeIconDrawable(IconName.REFRESH, 0)
    private val closeIcon = StrokeIconDrawable(IconName.CLOSE, 0)
    private var webView: WebView? = null
    private val prefs by lazy { context.getSharedPreferences("stage", Context.MODE_PRIVATE) }
    private val isolated by lazy { WebViewFeature.isFeatureSupported(WebViewFeature.MULTI_PROFILE) }
    private fun profileName(platform: Platform) = "intercut_${platform.name}"
    private fun wasOpened(platform: Platform) = prefs.getBoolean(profileName(platform), false)
    private fun domain(platform: Platform) = when (platform) {
        Platform.BILIBILI -> "bilibili.com"
        Platform.HUYA -> "huya.com"
        Platform.DOUYU -> "douyu.com"
        Platform.DOUYIN -> "douyin.com"
    }

    private fun cookies(platform: Platform): CookieManager =
        if (isolated) ProfileStore.getInstance().getOrCreateProfile(profileName(platform)).cookieManager
        else CookieManager.getInstance()

    fun biliCookies(): CookieManager? = cookiesFor(Platform.BILIBILI)

    fun cookiesFor(platform: Platform): CookieManager? = if (wasOpened(platform)) cookies(platform) else null

    fun signedIn(platform: Platform): Boolean {
        if (!wasOpened(platform)) return false
        val url = PlatformLabels.mobileLoginUrl(platform)
        return hasSession(platform, url) || hasSession(platform, "https://${domain(platform)}/")
    }

    fun logout(platform: Platform, done: () -> Unit) {
        teardownWebView()
        if (isolated) {
            val store = ProfileStore.getInstance()
            val profile = store.getProfile(profileName(platform))
            if (profile == null) {
                prefs.edit().remove(profileName(platform)).apply()
                done()
                return
            }
            profile.webStorage.deleteAllData()
            profile.cookieManager.removeAllCookies {
                prefs.edit().remove(profileName(platform)).apply()
                done()
            }
        } else {
            // Older WebViews share a cookie jar. Only expire this site's visible cookies.
            val manager = cookies(platform)
            val domain = domain(platform)
            for (url in listOf(PlatformLabels.mobileLoginUrl(platform), "https://$domain/")) {
                for (cookie in manager.getCookie(url).orEmpty().split(';')) {
                    val name = cookie.substringBefore('=').trim()
                    if (name.isEmpty()) continue
                    manager.setCookie(url, "$name=; Max-Age=0; Path=/; Secure")
                    manager.setCookie(url, "$name=; Max-Age=0; Domain=.$domain; Path=/; Secure")
                }
            }
            prefs.edit().remove(profileName(platform)).apply()
            done()
        }
    }

    init {
        body.orientation = LinearLayout.VERTICAL
        val header = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(Metrics.dp(context, 16f), 0, Metrics.dp(context, 8f), Metrics.dp(context, 6f))
        }
        Typography.title(titleView)
        header.addView(titleView, LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f))

        val iconPad = Metrics.dp(context, 12f)
        val refreshBtn = ImageView(context).apply {
            contentDescription = "刷新"
            setImageDrawable(refreshIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener {
                Haptics.tick(it)
                webView?.reload()
            }
        }
        val closeBtn = ImageView(context).apply {
            contentDescription = "关闭"
            setImageDrawable(closeIcon)
            setPadding(iconPad, iconPad, iconPad, iconPad)
            setOnClickListener {
                Haptics.tick(it)
                dismiss()
            }
        }
        val btnSize = Metrics.dp(context, 48f)
        header.addView(refreshBtn, LinearLayout.LayoutParams(btnSize, btnSize))
        header.addView(closeBtn, LinearLayout.LayoutParams(btnSize, btnSize))

        body.addView(header, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
        sheetContainer.addView(body, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))


    }

    override fun canContentScrollUp() = webView?.canScrollVertically(-1) == true

    override fun applyPalette(newPalette: ColorPalette) {
        super.applyPalette(newPalette)
        titleView.setTextColor(newPalette.inkPrimary)
        refreshIcon.setColor(newPalette.inkPrimary)
        closeIcon.setColor(newPalette.inkPrimary)
    }

    @SuppressLint("SetJavaScriptEnabled")
    fun openPlatform(platform: Platform) {
        prefs.edit().putBoolean(profileName(platform), true).apply()
        titleView.text = PlatformLabels.shortName(platform)
        teardownWebView()

        val wv = WebView(context).apply {
            if (isolated) WebViewCompat.setProfile(this, profileName(platform))
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.mediaPlaybackRequiresUserGesture = true
            cookies(platform).setAcceptCookie(true)
            cookies(platform).setAcceptThirdPartyCookies(this, true)
            webChromeClient = WebChromeClient()
            webViewClient = object : WebViewClient() {
                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    if (view === webView && isOpened) checkCookies(platform, url)
                }
            }
        }
        webView = wv
        body.addView(wv, LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, 0, 1f))
        wv.loadUrl(PlatformLabels.mobileLoginUrl(platform))
        open()
    }

    private fun checkCookies(platform: Platform, url: String?) {
        val u = url ?: return
        val uri = android.net.Uri.parse(u)
        val domain = domain(platform)
        val host = uri.host ?: return
        if (uri.scheme != "https" || (host != domain && !host.endsWith(".$domain"))) return
        if (hasSession(platform, u)) {
            onLoginDetected(platform)
            dismiss()
        }
    }

    private fun hasSession(platform: Platform, url: String): Boolean {
        val cookies = cookies(platform).getCookie(url).orEmpty().split(';')
            .filter { it.substringAfter('=', "").isNotBlank() }.map { it.trim().substringBefore('=') }
        return when (platform) {
            Platform.BILIBILI -> "SESSDATA" in cookies
            Platform.HUYA -> "yyuid" in cookies || "udb_uid" in cookies
            Platform.DOUYU -> "acf_uid" in cookies || "acf_auth" in cookies
            Platform.DOUYIN -> "sessionid" in cookies || "sid_tt" in cookies
        }
    }

    fun teardownWebView() {
        webView?.let { wv ->
            body.removeView(wv)
            wv.stopLoading()
            wv.destroy()
        }
        webView = null
    }
}
