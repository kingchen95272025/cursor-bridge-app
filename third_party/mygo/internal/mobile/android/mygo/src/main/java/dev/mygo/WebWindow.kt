// Windows showing web pages, in Android's WebView.

package dev.mygo

import android.Manifest
import android.app.Activity
import android.app.DownloadManager
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.os.Message
import android.provider.MediaStore
import android.view.View
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.PermissionRequest
import android.webkit.RenderProcessGoneDetail
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.Toast
import java.io.File
import java.io.FileOutputStream
import java.io.OutputStream
import org.json.JSONObject
import org.json.JSONTokener
import androidx.webkit.ScriptHandler
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong

class WebWindow(context: Context, c: CreateWindowCall) : HostWindow(context, c.id) {
    private val frame = FrameLayout(context)
    override val view: View get() = frame
    val web = WebView(context)
    /** Whether the page slows down while it can't be seen: not with ThrottlingOff. */
    val throttles = !c.noBackgroundThrottling
    private val schemes = c.schemes.toSet()
    private var scripts = ArrayList<ScriptHandler>()
    private var defaultUA = ""
    private var suffix = c.userAgentSuffix
    private val ui = Handler(Looper.getMainLooper())
    /** Whether the web view showed a page, which it keeps in a new Activity. */
    var pageShown = false
        private set

    init {
        val s = web.settings
        s.javaScriptEnabled = true
        s.domStorageEnabled = true
        s.databaseEnabled = true
        s.mediaPlaybackRequiresUserGesture = !c.autoplay
        s.setSupportMultipleWindows(true)
        s.javaScriptCanOpenWindowsAutomatically = true
        s.setSupportZoom(c.pinchZoom)
        s.builtInZoomControls = c.pinchZoom
        s.displayZoomControls = false
        defaultUA = s.userAgentString
        setUserAgent(c.userAgent)
        WebView.setWebContentsDebuggingEnabled(c.inspectable)
        web.addJavascriptInterface(Bridge(this), "mygoAndroid")
        web.webViewClient = Client()
        web.webChromeClient = Chrome()
        setupDownloads()
        setScripts(c.scripts, c.scriptFlags)
        if (WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) {
            WebViewCompat.addDocumentStartJavaScript(web, Schemes.bodyScript, setOf("*"))
            // Local patch (cursor-bridge-app): the app's page fills the whole
            // screen now and keeps its header and dock clear of the system
            // bars itself. An Android WebView reports env(safe-area-inset-*)
            // as 0 even when it covers the bars, so the host tells the page
            // the covered room in window.__mygoSafeArea (DIPs), updated on
            // every insets change and page navigation.
            WebViewCompat.addDocumentStartJavaScript(web, SafeAreaDefaultScript, setOf("*"))
        }
        // The web view's own background, which the bars around it take,
        // until the app gives one.
        val dark = context.resources.configuration.uiMode and android.content.res.Configuration.UI_MODE_NIGHT_MASK ==
            android.content.res.Configuration.UI_MODE_NIGHT_YES
        fill = if (dark) 0xFF121212.toInt() else android.graphics.Color.WHITE
        // Local patch (cursor-bridge-app): paint the frame and the web view
        // with it right away. An Android WebView has no background of its own
        // until one is set, so before its page paints (a cold start, a reload)
        // the area around the system bars and the page area would show two
        // different colors; the app's background (CreateWindow) still replaces
        // this when it gives one.
        frame.setBackgroundColor(fill)
        web.setBackgroundColor(fill)
        frame.addView(web, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
    }

    /**
     * Lays the page out over the whole window (edge to edge, under the status
     * and navigation bars and the cutout) and above the keyboard.
     *
     * Local patch (cursor-bridge-app): the host used to keep the page inside
     * the system's bars with margins, which left the page not filling the
     * screen (the bar areas only showed the window background) and made the
     * page height jump between full screen and the safe area while it loaded.
     * The page fills the screen now and keeps its header and dock clear of
     * the bars itself; only the keyboard still shrinks it (bottom margin), as
     * before. The left and right bars (landscape) keep their margins: the
     * page has no left/right safe-area rules.
     */
    override fun insetsChanged() {
        val c = covered()
        val lp = web.layoutParams as FrameLayout.LayoutParams
        val bottom = c[4]
        if (lp.leftMargin != c[1] || lp.topMargin != 0 || lp.rightMargin != c[3] || lp.bottomMargin != bottom) {
            lp.setMargins(c[1], 0, c[3], bottom)
            web.layoutParams = lp
        }
        pushSafeArea(false)
        reportSize()
    }

    /**
     * Tells the page, in window.__mygoSafeArea (DIPs), how much of it the
     * system's bars cover: the top (status bar / cutout) and the bottom
     * (navigation bar / gesture bar, leaving out what the keyboard takes —
     * the keyboard shrinks the web view instead). The left and right bars
     * keep their margins, so the page needs no room for them.
     */
    private var safeAreaJs = ""

    private fun pushSafeArea(force: Boolean = true) {
        val c = covered()
        val d = context.resources.displayMetrics.density.toFloat().takeIf { it > 0f } ?: 1f
        val top = c[0] / d
        val bottom = maxOf(0, c[2] - c[4]) / d
        val js = "window.__mygoSafeArea={top:$top,right:0,bottom:$bottom,left:0};" +
            "try{window.dispatchEvent(new Event('mygo-safe-area'))}catch(e){}"
        // Same insets as last time (a navigation resets the page's copy, so
        // onPageStarted/onPageCommitVisible pass force): don't make the page
        // re-run its style with the same numbers.
        if (!force && js == safeAreaJs) return
        safeAreaJs = js
        web.evaluateJavascript(js, null)
    }

    override fun setBackground(argb: Int) {
        frame.setBackgroundColor(argb)
        web.setBackgroundColor(argb)
    }

    fun setUserAgent(ua: String) {
        var v = ua.ifEmpty { defaultUA }
        if (suffix.isNotEmpty()) v += " $suffix"
        web.settings.userAgentString = v
    }

    fun setScripts(sources: List<String>, flags: List<String>) {
        for (h in scripts) h.remove()
        scripts = ArrayList()
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) return
        for ((i, src) in sources.withIndex()) {
            val f = flags.getOrElse(i) { "" }
            var js = src
            if (f.contains('e')) js = "document.readyState==='loading'?document.addEventListener('DOMContentLoaded',function(){$js},{once:true}):(function(){$js})();"
            if (!f.contains('a')) js = "if(window===window.top){$js}"
            scripts.add(WebViewCompat.addDocumentStartJavaScript(web, js, setOf("*")))
        }
    }

    fun load(url: String) {
        web.loadUrl(url)
    }

    fun loadHTML(html: String, base: String) {
        web.loadDataWithBaseURL(base.ifEmpty { null }, html, "text/html", "utf-8", null)
    }

    // The body is compiled as part of the script evaluateJavascript runs, which the page's Content Security
    // Policy does not govern; an AsyncFunction made from a string in the page is eval, which a policy without
    // 'unsafe-eval' refuses. Its function sits at the top level of the script: the code sees the page's globals
    // and none of the names in here. A script that does not compile runs nothing and answers null. Once the body
    // has started the script answers 1 whatever the page made of then and mygoAndroid, so that a compile error,
    // after which Eval runs the code again as statements, is never reported for code that ran.
    fun callAsync(req: Long, body: String) {
        val js = "(function(p,r){try{p.then(function(v){mygoAndroid.asyncResult(r,String(v),'')}," +
            "function(e){mygoAndroid.asyncResult(r,'',String(e&&e.message||e))})}" +
            "catch(e){try{mygoAndroid.asyncResult(r,'',String(e&&e.message||e))}catch(e){}}return 1})" +
            "((async function(){\n$body\n})(),$req)"
        web.evaluateJavascript(js) { v ->
            if (v != "1") Go.send(Event.asyncResult(req, "", "SyntaxError: the script does not compile"))
        }
    }

    fun capture(req: Long) {
        if (web.width == 0 || web.height == 0) {
            Go.send(Event.captured(req, ByteArray(0), "mygo: the page shows nothing"))
            return
        }
        val bmp = Bitmap.createBitmap(web.width, web.height, Bitmap.Config.ARGB_8888)
        web.draw(Canvas(bmp))
        val out = ByteArrayOutputStream()
        bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
        bmp.recycle()
        Go.send(Event.captured(req, out.toByteArray(), ""))
    }

    override fun close() {
        web.stopLoading()
        web.removeJavascriptInterface("mygoAndroid")
        web.destroy()
    }

    // ---- Downloads (local patch, cursor-bridge-app) -----------------------------------------
    // Android's WebView hands downloads to a DownloadListener and saves nothing on its own;
    // this host had no listener, so blob / data / http(s) downloads started by a page were
    // dropped silently (page exports, file downloads). Saved to the public Downloads folder:
    //   blob: / data: — the page's own bytes, read through the page and written to MediaStore
    //                   (Downloads) on Android 10+; older releases fall back to the app's own
    //                   external Downloads directory.
    //   http(s):      — handed to DownloadManager with the page's cookies and user agent.
    private fun setupDownloads() {
        web.setDownloadListener { url, userAgent, contentDisposition, mimetype, _ ->
            if (url.isNullOrBlank()) return@setDownloadListener
            val lower = url.lowercase()
            if (lower.startsWith("blob:") || lower.startsWith("data:")) {
                // DownloadListener 拿不到 a[download] 的文件名（blob/data 没有响应头）：先向页面
                // 取它点击下载锚点前写下的建议名（window.__bridgeDownloadName，读后即清）。
                web.evaluateJavascript("(function(){try{var n=window.__bridgeDownloadName||'';window.__bridgeDownloadName='';return n}catch(e){return ''}})()") { raw ->
                    val hinted = decodeJsString(raw).orEmpty().trim()
                    val name = if (hinted.isNotEmpty()) sanitizeDownloadName(hinted) else downloadFileName(url, contentDisposition)
                    saveSyntheticDownload(url, name, mimetype)
                }
                return@setDownloadListener
            }
            val name = downloadFileName(url, contentDisposition)
            when {
                lower.startsWith("http://") || lower.startsWith("https://") -> saveHttpDownload(url, userAgent, name, mimetype)
                else -> toast("无法下载：不支持的地址")
            }
        }
    }

    private fun toast(message: String) {
        val app = web.context.applicationContext
        ui.post { Toast.makeText(app, message, Toast.LENGTH_LONG).show() }
    }

    private fun downloadFileName(url: String, contentDisposition: String?): String {
        var name = ""
        val cd = contentDisposition?.trim().orEmpty()
        if (cd.isNotEmpty()) {
            val star = Regex("filename\\*=([^']*)''([^;]+)", RegexOption.IGNORE_CASE).find(cd)
            if (star != null) {
                try { name = java.net.URLDecoder.decode(star.groupValues[2].trim(), star.groupValues[1].ifBlank { "UTF-8" }) } catch (_: Exception) { }
            }
            if (name.isEmpty()) {
                val m = Regex("filename=\"([^\"]+)\"").find(cd) ?: Regex("filename=([^;]+)").find(cd)
                if (m != null) name = m.groupValues[1].trim()
            }
            if (name.isEmpty() && !cd.contains('=') && !cd.contains(';')) name = cd
        }
        if (name.isEmpty() && !url.startsWith("blob:", true) && !url.startsWith("data:", true)) {
            name = try { Uri.decode(Uri.parse(url).lastPathSegment ?: "") } catch (_: Exception) { "" }
        }
        return sanitizeDownloadName(name)
    }

    private fun sanitizeDownloadName(raw: String): String {
        var name = raw.substringAfterLast('/').substringAfterLast('\\')
        name = name.replace(Regex("[\\u0000-\\u001f\\u007f]"), "_").trim()
        if (name.isEmpty() || name == "." || name == "..") name = "download"
        if (name.length > 160) name = name.take(160)
        return name
    }

    private fun decodeJsString(raw: String?): String? {
        if (raw.isNullOrEmpty() || raw == "null") return null
        return try {
            when (val v = JSONTokener(raw).nextValue()) {
                is String -> v
                else -> null
            }
        } catch (_: Exception) { null }
    }

    private fun saveHttpDownload(url: String, userAgent: String?, name: String, mime: String?) {
        try {
            val app = web.context.applicationContext
            val dm = app.getSystemService(Context.DOWNLOAD_SERVICE) as DownloadManager
            val req = DownloadManager.Request(Uri.parse(url))
                .setTitle(name)
                .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
                .setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, name)
            if (!mime.isNullOrBlank()) req.setMimeType(mime)
            if (!userAgent.isNullOrBlank()) req.addRequestHeader("User-Agent", userAgent)
            val cookie = CookieManager.getInstance().getCookie(url)
            if (!cookie.isNullOrBlank()) req.addRequestHeader("Cookie", cookie)
            dm.enqueue(req)
            toast("已开始下载：$name")
        } catch (e: Exception) {
            toast("下载失败：${e.message ?: e.toString()}")
        }
    }

    private fun cleanupSyntheticDownload() {
        web.evaluateJavascript("(function(){try{window.__mygoDl=null;window.__mygoDlErr=''}catch(e){}})()", null)
    }

    private fun saveSyntheticDownload(url: String, name: String, mime: String?) {
        val js = "(function(){try{window.__mygoDl=null;window.__mygoDlErr='';var u=" + JSONObject.quote(url) + ";" +
            "if(u.indexOf('data:')===0){var comma=u.indexOf(',');var head=u.substring(5,comma);var body=u.substring(comma+1);" +
            "var isB64=head.indexOf(';base64')>=0;var b64=isB64?body:btoa(unescape(encodeURIComponent(decodeURIComponent(body))));" +
            "window.__mygoDl={b64:b64,mime:head.split(';')[0]||'application/octet-stream'};return 'ok'}" +
            "fetch(u).then(function(r){return r.arrayBuffer()}).then(function(buf){var bytes=new Uint8Array(buf);var s='';var CH=0x8000;" +
            "for(var i=0;i<bytes.length;i+=CH){s+=String.fromCharCode.apply(null,bytes.subarray(i,i+CH))}" +
            "window.__mygoDl={b64:btoa(s),mime:" + JSONObject.quote(mime ?: "") + "||'application/octet-stream'}})" +
            ".catch(function(e){window.__mygoDlErr=String(e)});return 'ok'}catch(e){window.__mygoDlErr=String(e);return 'err'}})()"
        web.evaluateJavascript(js, null)
        val deadline = System.currentTimeMillis() + 30000
        fun poll() {
            if (System.currentTimeMillis() > deadline) { cleanupSyntheticDownload(); toast("保存失败：读取文件超时"); return }
            web.evaluateJavascript("(window.__mygoDlErr?('E:'+window.__mygoDlErr):(window.__mygoDl?('K:'+window.__mygoDl.mime+':'+window.__mygoDl.b64.length):''))") { raw ->
                val value = decodeJsString(raw).orEmpty()
                when {
                    value.isEmpty() -> ui.postDelayed({ poll() }, 60)
                    value.startsWith("E:") -> { cleanupSyntheticDownload(); toast("保存失败：" + value.substring(2)) }
                    else -> {
                        val parts = value.split(":", limit = 3)
                        val outMime = parts.getOrNull(1)?.takeIf { it.isNotBlank() }?.let { if (mime.isNullOrBlank()) it else mime } ?: "application/octet-stream"
                        val total = parts.getOrNull(2)?.toIntOrNull() ?: 0
                        streamSyntheticDownload(name, outMime, total)
                    }
                }
            }
        }
        ui.postDelayed({ poll() }, 60)
    }

    private fun openDownloadSink(name: String, mime: String): Pair<OutputStream, Uri?>? {
        val ctx = web.context
        return try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                val resolver = ctx.contentResolver
                val values = ContentValues().apply {
                    put(MediaStore.Downloads.DISPLAY_NAME, name)
                    put(MediaStore.Downloads.MIME_TYPE, mime)
                    put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS)
                    put(MediaStore.Downloads.IS_PENDING, 1)
                }
                val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: return null
                val out = resolver.openOutputStream(uri)
                if (out == null) { resolver.delete(uri, null, null); return null }
                Pair(out, uri)
            } else {
                @Suppress("DEPRECATION")
                val dir = ctx.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: ctx.filesDir
                dir.mkdirs()
                var file = File(dir, name)
                if (file.exists()) {
                    val dot = name.lastIndexOf('.')
                    val stem = if (dot > 0) name.substring(0, dot) else name
                    val ext = if (dot > 0) name.substring(dot) else ""
                    var n = 2
                    while (file.exists()) { file = File(dir, "$stem ($n)$ext"); n += 1 }
                }
                Pair(FileOutputStream(file), null)
            }
        } catch (_: Exception) { null }
    }

    private fun finishDownloadSink(uri: Uri?, ok: Boolean) {
        if (uri == null) return
        try {
            val resolver = web.context.contentResolver
            if (ok) resolver.update(uri, ContentValues().apply { put(MediaStore.Downloads.IS_PENDING, 0) }, null, null)
            else resolver.delete(uri, null, null)
        } catch (_: Exception) { }
    }

    private fun streamSyntheticDownload(name: String, mime: String, totalB64: Int) {
        val sink = openDownloadSink(name, mime)
        if (sink == null) { cleanupSyntheticDownload(); toast("保存失败：无法创建文件"); return }
        val (out, uri) = sink
        var offset = 0
        fun done(ok: Boolean, err: String = "") {
            try { out.close() } catch (_: Exception) { }
            cleanupSyntheticDownload()
            finishDownloadSink(uri, ok)
            if (ok) toast("已保存到下载：$name") else toast("保存失败：" + err.ifBlank { "未知错误" })
        }
        fun next() {
            val remaining = totalB64 - offset
            if (remaining <= 0) { done(true); return }
            val len = minOf(65536, remaining)
            web.evaluateJavascript("window.__mygoDl.b64.substr($offset, $len)") { raw ->
                val chunk = decodeJsString(raw).orEmpty()
                if (chunk.isEmpty()) {
                    done(false, "读取数据失败")
                    return@evaluateJavascript
                }
                try {
                    out.write(android.util.Base64.decode(chunk, android.util.Base64.DEFAULT))
                } catch (e: Exception) {
                    done(false, e.message ?: "写入失败")
                    return@evaluateJavascript
                }
                offset += chunk.length
                ui.postDelayed({ next() }, 0)
            }
        }
        next()
    }

    private fun reportState() {
        Go.send(Event.pageState(id, web.url ?: "", web.title ?: "", web.progress < 100, web.canGoBack(), web.canGoForward()))
        HostImpl.updateBack()
    }

    /** Whether url is one of the app's schemes, served at https://<scheme>.localhost. */
    private fun appHost(url: Uri): Boolean {
        val host = url.host ?: return false
        if (url.scheme != "https" || !host.endsWith(".localhost")) return false
        val rest = host.removeSuffix(".localhost")
        return schemes.any { rest == it || rest.endsWith(".$it") }
    }

    private class Bridge(val w: WebWindow) {
        @JavascriptInterface
        fun postMessage(text: String) = Go.send(Event.message(w.id, text))

        // Only the callback of evaluateJavascript, which the page cannot call, says that a script does not
        // compile: an error the page reports never starts with SyntaxError, which has Eval run the code again.
        @JavascriptInterface
        fun asyncResult(req: Long, result: String, error: String) {
            Go.send(Event.asyncResult(req, result, if (error.startsWith("SyntaxError")) "Uncaught $error" else error))
        }

        /** The body of a request to the app's schemes, which Android does not give shouldInterceptRequest. */
        @JavascriptInterface
        fun putBody(id: String, base64: String) = Schemes.putBody(id, base64)
    }

    private inner class Client : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, r: WebResourceRequest): Boolean {
            val url = r.url
            val scheme = url.scheme?.lowercase()
            if (scheme != "http" && scheme != "https" && scheme != "about" && scheme != "data" && scheme != "blob" && scheme != "javascript") {
                // mailto:, tel:, other apps' links.
                try {
                    (HostImpl.activity ?: context).startActivity(Intent(Intent.ACTION_VIEW, url))
                } catch (_: Exception) {
                }
                return true
            }
            if (!r.isForMainFrame) return false
            val reply = Go.ask(Event.willNavigate(id, url.toString(), true, r.hasGesture(), r.isRedirect, false))
            return reply != null && !WillNavigateReply(reply).allow
        }

        // Android's web view starts a page as it commits it: the page's
        // scripts run after, and the core trusts them by the committed URL.
        override fun onPageStarted(view: WebView, url: String, favicon: Bitmap?) {
            Go.send(Event.navigationStarted(id, url))
            Go.send(Event.navigationCommitted(id, url))
            reportState()
            // Local patch (cursor-bridge-app): a reload or navigation makes a
            // new document, so the page's safe area is told again.
            pushSafeArea()
        }

        override fun onPageCommitVisible(view: WebView, url: String) {
            pageShown = true
            HostImpl.drew = true
            pushSafeArea()
        }

        override fun onPageFinished(view: WebView, url: String) {
            reportState()
            Go.send(Event.loadFinished(id))
        }

        override fun doUpdateVisitedHistory(view: WebView, url: String, isReload: Boolean) = reportState()

        override fun onReceivedError(view: WebView, r: WebResourceRequest, e: WebResourceError) {
            if (r.isForMainFrame) Go.send(Event.loadFailed(id, r.url.toString(), e.errorCode.toLong(), e.description.toString()))
        }

        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            Go.send(Event.processGone(id, if (detail.didCrash()) "crashed" else "killed"))
            return true
        }

        override fun shouldInterceptRequest(view: WebView, r: WebResourceRequest): WebResourceResponse? {
            if (!appHost(r.url)) return null
            return Schemes.request(id, r)
        }
    }

    private inner class Chrome : WebChromeClient() {
        override fun onReceivedTitle(view: WebView, title: String?) = reportState()

        // The page's console, in the app's log, as the inspector shows it.
        override fun onConsoleMessage(m: android.webkit.ConsoleMessage): Boolean {
            val level = when (m.messageLevel()) {
                android.webkit.ConsoleMessage.MessageLevel.ERROR -> android.util.Log.ERROR
                android.webkit.ConsoleMessage.MessageLevel.WARNING -> android.util.Log.WARN
                else -> android.util.Log.INFO
            }
            android.util.Log.println(level, "mygo", "console: ${m.message()} (${m.sourceId()}:${m.lineNumber()})")
            return true
        }

        override fun onCreateWindow(view: WebView, dialog: Boolean, gesture: Boolean, msg: Message): Boolean {
            // The page's new window: its URL comes with the first load of a
            // web view made for it, which the app's window then takes.
            val probe = WebView(view.context)
            probe.webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(v: WebView, r: WebResourceRequest): Boolean {
                    val url = r.url.toString()
                    val reply = Go.ask(Event.newWindow(id, url, gesture))
                    if (reply == null || !NewWindowReply(reply).handled) {
                        if (gesture) try {
                            (HostImpl.activity ?: context).startActivity(Intent(Intent.ACTION_VIEW, r.url))
                        } catch (_: Exception) {
                        }
                    }
                    v.destroy()
                    return true
                }
            }
            (msg.obj as WebView.WebViewTransport).webView = probe
            msg.sendToTarget()
            return true
        }

        override fun onCloseWindow(window: WebView) {
            Go.send(Event.closedByPage(id))
        }

        override fun onPermissionRequest(request: PermissionRequest) {
            val kinds = request.resources.mapNotNull {
                when (it) {
                    PermissionRequest.RESOURCE_VIDEO_CAPTURE -> "camera"
                    PermissionRequest.RESOURCE_AUDIO_CAPTURE -> "microphone"
                    else -> null
                }
            }
            val reply = Go.ask(Event.permissionRequested(id, kinds, request.origin.toString()))
            if (reply == null || !PermissionRequestedReply(reply).allow) {
                request.deny()
                return
            }
            // The system's permissions too, which the app's manifest declares.
            val need = kinds.map { if (it == "camera") Manifest.permission.CAMERA else Manifest.permission.RECORD_AUDIO }
                .filter { context.checkSelfPermission(it) != PackageManager.PERMISSION_GRANTED }
            val a = HostImpl.activity
            if (need.isEmpty() || a == null) {
                if (need.isEmpty()) request.grant(request.resources) else request.deny()
                return
            }
            pendingPermission = request
            a.requestPermissions(need.toTypedArray(), ASK_MEDIA)
        }

        // navigator.geolocation: the app's handler says, then the system's
        // permission, which the app's manifest declares.
        override fun onGeolocationPermissionsShowPrompt(origin: String, callback: android.webkit.GeolocationPermissions.Callback) {
            val reply = Go.ask(Event.permissionRequested(id, listOf("geolocation"), origin))
            if (reply == null || !PermissionRequestedReply(reply).allow) {
                callback.invoke(origin, false, false)
                return
            }
            PluginHost.requestPermissions(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION)) {
                callback.invoke(origin, it, false)
            }
        }

        override fun onShowFileChooser(view: WebView, callback: ValueCallback<Array<Uri>>, params: FileChooserParams): Boolean {
            val a = HostImpl.activity ?: return false
            fileCallback?.onReceiveValue(null)
            fileCallback = callback
            return try {
                @Suppress("DEPRECATION")
                a.startActivityForResult(params.createIntent().putExtra(Intent.EXTRA_ALLOW_MULTIPLE, params.mode == FileChooserParams.MODE_OPEN_MULTIPLE), CHOOSE_FILE)
                true
            } catch (e: Exception) {
                fileCallback = null
                false
            }
        }
    }

    companion object {
        private const val CHOOSE_FILE = 0x6d7b
        private const val ASK_MEDIA = 0x6d7c
        private var fileCallback: ValueCallback<Array<Uri>>? = null
        private var pendingPermission: PermissionRequest? = null

        fun activityResult(requestCode: Int, resultCode: Int, data: Intent?) {
            if (requestCode != CHOOSE_FILE) return
            val picked = fileChooserResult(
                resultCode,
                clipUris = {
                    val clip = data?.clipData
                    if (clip == null) emptyList() else List(clip.itemCount) { clip.getItemAt(it).uri }
                },
                parseResult = { WebChromeClient.FileChooserParams.parseResult(resultCode, data) },
            )
            fileCallback?.onReceiveValue(picked)
            fileCallback = null
        }

        fun permissionsResult(requestCode: Int, results: IntArray) {
            if (requestCode != ASK_MEDIA) return
            val r = pendingPermission ?: return
            pendingPermission = null
            if (results.isNotEmpty() && results.all { it == PackageManager.PERMISSION_GRANTED }) r.grant(r.resources) else r.deny()
        }
    }
}

/**
 * Resolves the URIs picked for a web page's <input type="file">.
 * WebChromeClient.FileChooserParams.parseResult reads only Intent.data,
 * dropping results a picker returns in clipData (multiple files, or even a
 * single file from pickers such as Samsung's My Files).
 *
 * Local patch (cursor-bridge-app): ported from upstream egoist/mygo #4670
 * (commit a434f550, in v1.0.0-beta.16); drop this file's patch once the
 * project upgrades to a Mygo release that contains it.
 */
internal inline fun <reified T> fileChooserResult(
    resultCode: Int,
    clipUris: () -> List<T?>,
    parseResult: () -> Array<T>?,
): Array<T>? {
    if (resultCode == Activity.RESULT_OK) {
        val picked = clipUris().filterNotNull()
        if (picked.isNotEmpty()) return picked.toTypedArray()
    }
    return parseResult()
}

/**
 * Local patch (cursor-bridge-app): the page's safe area starts empty until
 * WebWindow.pushSafeArea tells the real one (window.__mygoSafeArea, DIPs).
 */
private const val SafeAreaDefaultScript =
    "window.__mygoSafeArea=window.__mygoSafeArea||{top:0,right:0,bottom:0,left:0};"

/**
 * The app's schemes: Android's web view loads none of its own, so they
 * are served at https://<scheme>.localhost, whose requests go to Go
 * (shouldInterceptRequest, on a thread of the web view's), which answers
 * with SchemeRespond, SchemeData and SchemeFinish. Android gives no body
 * of a request: fetch and XMLHttpRequest put theirs aside (bodyScript).
 */
object Schemes {
    private val next = AtomicLong()
    private val pending = java.util.concurrent.ConcurrentHashMap<Long, Pending>()
    private val bodies = java.util.concurrent.ConcurrentHashMap<String, ByteArray>()
    private const val BODY_HEADER = "X-MyGo-Body"

    fun putBody(id: String, base64: String) {
        if (bodies.size > 64) bodies.clear() // bodies of requests that never came
        bodies[id] = android.util.Base64.decode(base64, android.util.Base64.NO_WRAP)
    }

    /**
     * Puts the bodies of fetch's and XMLHttpRequest's requests to the app's
     * schemes (https URLs of the hosts under localhost) aside through putBody, and has the
     * requests name them in a header, which request takes them back by.
     */
    val bodyScript = """
(() => {
  if (!window.mygoAndroid || window.__mygoBodies) return;
  window.__mygoBodies = true;
  const app = (u) => { try { const x = new URL(u, location.href); return x.protocol === 'https:' && x.hostname.endsWith('.localhost'); } catch (e) { return false; } };
  const put = (buf) => {
    const b = new Uint8Array(buf);
    let s = '';
    for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode.apply(null, b.subarray(i, i + 0x8000));
    const id = Date.now().toString(36) + Math.random().toString(36).slice(2);
    window.mygoAndroid.putBody(id, btoa(s));
    return id;
  };
  const fetch0 = window.fetch;
  window.fetch = async function (input, init) {
    const req = new Request(input, init);
    if (!app(req.url) || req.method === 'GET' || req.method === 'HEAD' || req.body === null) return fetch0.call(this, input, init);
    const headers = new Headers(req.headers);
    headers.set('$BODY_HEADER', put(await req.arrayBuffer()));
    return fetch0.call(this, req.url, { method: req.method, headers, credentials: req.credentials, cache: req.cache,
      redirect: req.redirect, referrer: req.referrer, signal: req.signal, mode: req.mode });
  };
  const open0 = XMLHttpRequest.prototype.open, send0 = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function (method, url, async) {
    this.__mygo = { method: String(method).toUpperCase(), url: String(url), async: async !== false };
    return open0.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function (body) {
    const m = this.__mygo;
    if (!m || !m.async || body == null || m.method === 'GET' || m.method === 'HEAD' || !app(m.url)) return send0.call(this, body);
    const r = new Response(body), type = r.headers.get('content-type');
    r.arrayBuffer().then((buf) => {
      if (type) try { this.setRequestHeader('Content-Type', type); } catch (e) {}
      this.setRequestHeader('$BODY_HEADER', put(buf));
      send0.call(this);
    });
  };
})();
"""

    private class Pending {
        val responded = CountDownLatch(1)
        var status = 200
        var header = HashMap<String, String>()
        val body = BodyStream()
    }

    fun request(window: Long, r: WebResourceRequest): WebResourceResponse {
        val req = next.incrementAndGet()
        val p = Pending()
        pending[req] = p
        val header = ArrayList<String>()
        var body: ByteArray? = null
        for ((k, v) in r.requestHeaders) {
            if (k.equals(BODY_HEADER, true)) {
                body = bodies.remove(v)
                continue
            }
            header.add(k)
            header.add(v)
        }
        Go.send(Event.schemeRequest(window, req, r.method, r.url.toString(), header, body ?: ByteArray(0), body != null))
        if (!p.responded.await(60, TimeUnit.SECONDS)) {
            pending.remove(req)
            Go.send(Event.schemeCancel(req))
            return WebResourceResponse("text/plain", "utf-8", 504, "Gateway Timeout", emptyMap(), "".byteInputStream())
        }
        val type = p.header.entries.firstOrNull { it.key.equals("Content-Type", true) }?.value ?: "application/octet-stream"
        val mime = type.substringBefore(';').trim()
        val charset = Regex("charset=([^;]+)", RegexOption.IGNORE_CASE).find(type)?.groupValues?.get(1)?.trim()
        // A WebResourceResponse takes no redirect.
        val status = if (p.status in 300..399) 200 else p.status
        // The web view answers a Range itself, skipping the body to the range's first byte: a partial body
        // Go gave (206, as http.ServeContent's) already starts there, so those bytes are skipped for free.
        if (status == 206) {
            val range = p.header.entries.firstOrNull { it.key.equals("Content-Range", true) }?.value
            Regex("""^\s*bytes\s+(\d+)-""", RegexOption.IGNORE_CASE).find(range ?: "")?.let {
                p.body.before = it.groupValues[1].toLongOrNull() ?: 0
            }
        }
        return WebResourceResponse(mime, charset, status, reason(status), p.header, p.body)
    }

    private fun reason(status: Int) = when (status) {
        200 -> "OK"; 204 -> "No Content"; 206 -> "Partial Content"; 304 -> "Not Modified"
        400 -> "Bad Request"; 403 -> "Forbidden"; 404 -> "Not Found"; 500 -> "Internal Server Error"
        else -> "Status $status"
    }

    fun respond(c: SchemeRespondCall) {
        val p = pending[c.req] ?: return
        p.status = c.status.toInt()
        var i = 0
        while (i + 1 < c.header.size) {
            val k = c.header[i]
            p.header[k] = p.header[k]?.let { it + ", " + c.header[i + 1] } ?: c.header[i + 1]
            i += 2
        }
        p.responded.countDown()
    }

    fun data(req: Long, data: ByteArray) {
        pending[req]?.body?.queue?.put(data)
    }

    fun finish(req: Long, error: String?) {
        val p = pending.remove(req) ?: return
        if (p.responded.count > 0) {
            p.status = 500
            p.responded.countDown()
        }
        p.body.queue.put(ByteArray(0))
    }

    /** The body of a response, as Go writes it; an empty piece ends it. */
    private class BodyStream : InputStream() {
        val queue = LinkedBlockingQueue<ByteArray>()
        private var cur = ByteArray(0)
        private var at = 0
        private var done = false

        /** The bytes of the resource before the body (a partial one's), which skip passes without reading. */
        @Volatile
        var before = 0L

        override fun skip(n: Long): Long {
            if (n <= 0) return 0
            if (before > 0) {
                val k = minOf(n, before)
                before -= k
                return k
            }
            return super.skip(n)
        }

        private fun fill(): Boolean {
            while (at >= cur.size) {
                if (done) return false
                cur = queue.take()
                at = 0
                if (cur.isEmpty()) {
                    done = true
                    return false
                }
            }
            return true
        }

        override fun read(): Int = if (fill()) cur[at++].toInt() and 0xff else -1

        override fun read(b: ByteArray, off: Int, len: Int): Int {
            if (len == 0) return 0
            if (!fill()) return -1
            val n = minOf(len, cur.size - at)
            System.arraycopy(cur, at, b, off, n)
            at += n
            return n
        }
    }
}
