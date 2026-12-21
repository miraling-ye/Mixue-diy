package com.mixuediy.app

import android.annotation.SuppressLint
import android.content.ContentValues
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.provider.MediaStore
import android.util.Base64
import android.webkit.JavascriptInterface
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.webkit.WebViewAssetLoader
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

class MainActivity : AppCompatActivity() {
    companion object {
        private const val PREFS_NAME = "mixue_session"
        private const val KEY_TOKEN = "token"
        private const val KEY_CID = "cid"
        private const val KEY_PHONE = "phone"
    }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private val api = MixueApi()

    private lateinit var webView: WebView
    private var fileChooserCallback: ValueCallback<Array<Uri>>? = null

    @Volatile
    private var lastStrictPng: ByteArray? = null

    private val pickImageLauncher = registerForActivityResult(
        ActivityResultContracts.GetContent()
    ) { uri: Uri? ->
        fileChooserCallback?.onReceiveValue(if (uri != null) arrayOf(uri) else null)
        fileChooserCallback = null
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        api.webViewUA = MixueApi.buildWebViewUA(runCatching { WebSettings.getDefaultUserAgent(this) }.getOrNull())
        restoreSession()

        val assetLoader = WebViewAssetLoader.Builder()
            .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(this))
            .build()

        webView = WebView(this).apply {
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.allowFileAccess = false
            settings.cacheMode = WebSettings.LOAD_NO_CACHE
            addJavascriptInterface(NativeBridge(), "MixueNative")
            webViewClient = object : WebViewClient() {
                override fun shouldInterceptRequest(
                    view: WebView?,
                    request: WebResourceRequest
                ): WebResourceResponse? {
                    return assetLoader.shouldInterceptRequest(request.url)
                }
            }
            webChromeClient = object : WebChromeClient() {
                override fun onShowFileChooser(
                    webView: WebView?,
                    filePathCallback: ValueCallback<Array<Uri>>?,
                    fileChooserParams: FileChooserParams?
                ): Boolean {
                    fileChooserCallback?.onReceiveValue(null)
                    fileChooserCallback = filePathCallback
                    pickImageLauncher.launch("image/*")
                    return true
                }
            }
        }
        setContentView(webView)
        webView.loadUrl("https://appassets.androidplatform.net/assets/www/index.html")
    }

    override fun onDestroy() {
        super.onDestroy()
        scope.cancel()
        webView.destroy()
    }

    private fun restoreSession() {
        val prefs = getSharedPreferences(PREFS_NAME, MODE_PRIVATE)
        api.token = prefs.getString(KEY_TOKEN, "").orEmpty()
        api.cid = prefs.getString(KEY_CID, "").orEmpty()
        api.phone = prefs.getString(KEY_PHONE, "").orEmpty()
    }

    private fun saveSession() {
        getSharedPreferences(PREFS_NAME, MODE_PRIVATE).edit()
            .putString(KEY_TOKEN, api.token)
            .putString(KEY_CID, api.cid)
            .putString(KEY_PHONE, api.phone)
            .apply()
    }

    private fun clearSession() {
        api.token = ""
        api.cid = ""
        api.phone = ""
        getSharedPreferences(PREFS_NAME, MODE_PRIVATE).edit().clear().apply()
    }

    private fun maskedPhone(p: String): String {
        return if (p.length > 4) "*".repeat(p.length - 4) + p.takeLast(4) else p
    }

    private fun emitEvent(event: String, payload: JSONObject) {
        val js = "window.__onNativeEvent && window.__onNativeEvent(${JSONObject.quote(event)}, ${payload});"
        runOnUiThread { webView.evaluateJavascript(js, null) }
    }

    private fun emitLog(line: String) {
        val ts = SimpleDateFormat("HH:mm:ss", Locale.US).format(Date())
        emitEvent("log", JSONObject().put("t", ts).put("s", line))
    }

    inner class NativeBridge {
        @JavascriptInterface
        fun getSession() {
            val loggedIn = api.token.isNotEmpty()
            emitEvent(
                "session",
                JSONObject()
                    .put("logged_in", loggedIn)
                    .put("phone", maskedPhone(api.phone))
            )
        }

        @JavascriptInterface
        fun logout() {
            clearSession()
            emitLog("已退出登录并清除本机保存的凭证")
            emitEvent(
                "session",
                JSONObject()
                    .put("logged_in", false)
                    .put("phone", "")
            )
            emitEvent("toast", JSONObject().put("msg", "已退出登录"))
        }

        @JavascriptInterface
        fun sendCode(phone: String) {
            val clean = phone.trim()
            if (!Regex("^\\d{11}$").matches(clean)) {
                emitEvent("send_code", JSONObject().put("success", false).put("error", "请填写 11 位手机号"))
                return
            }
            emitLog("=== 登录：弹出官方人机校验页，请手动拖动滑块 ===")
            runOnUiThread {
                CaptchaDialog(
                    context = this@MainActivity,
                    onTicket = { ticket ->
                        emitLog("校验通过，已获取票据（${ticket.length} 字符），正在发码…")
                        scope.launch(Dispatchers.IO) {
                            val (verdict, detail) = api.sendSmsWithAppContract(clean, ticket)
                            emitLog("发码结果: $verdict ($detail)")
                            emitEvent(
                                "send_code",
                                JSONObject()
                                    .put("success", verdict == "sent")
                                    .put("verdict", verdict)
                                    .put("error", if (verdict == "sent") "" else detail)
                            )
                        }
                    },
                    onCancel = {
                        emitLog("已取消人机校验")
                        emitEvent("send_code", JSONObject().put("success", false).put("error", "已取消验证"))
                    }
                ).show()
            }
        }

        @JavascriptInterface
        fun loginVerify(phone: String, code: String) {
            scope.launch(Dispatchers.IO) {
                val (ok, msg) = api.loginWithSms(phone.trim(), code.trim())
                if (ok) saveSession()
                emitLog(if (ok) "登录成功（凭证已持久化保存到本机私密存储）" else msg)
                emitEvent(
                    "login",
                    JSONObject()
                        .put("success", ok)
                        .put("msg", if (ok) "登录成功（已本机保存，下次打开免登录）" else msg)
                        .put("phone", maskedPhone(phone.trim()))
                )
            }
        }

        @JavascriptInterface
        fun renderStrict(base64Png: String) {
            scope.launch(Dispatchers.Default) {
                try {
                    val raw = Base64.decode(base64Png, Base64.DEFAULT)
                    val strict = Png1Bit.encodeFromPngBytes(raw)
                    lastStrictPng = strict
                    val (ok, notes) = Png1Bit.checkFormat(strict)
                    val sha = Png1Bit.sha256Hex(strict)
                    val b64 = Base64.encodeToString(strict, Base64.NO_WRAP)
                    emitLog("严格 1-bit PNG 生成完成: ${strict.size} B, 校验 ${if (ok) "PASS" else "FAIL"}")
                    emitEvent(
                        "render",
                        JSONObject()
                            .put("success", true)
                            .put("bytes", strict.size)
                            .put("sha256", sha)
                            .put("compliant", ok)
                            .put("notes", JSONArray(notes))
                            .put("b64", b64)
                    )
                } catch (e: Exception) {
                    emitEvent("render", JSONObject().put("success", false).put("error", e.message ?: "编码失败"))
                }
            }
        }

        @JavascriptInterface
        fun uploadWork(cleanup: Boolean) {
            val png = lastStrictPng
            if (png == null) {
                emitEvent("upload", JSONObject().put("success", false).put("error", "请先生成成品图"))
                return
            }
            scope.launch(Dispatchers.IO) {
                val ok = api.uploadAndVerify(png, cleanup) { emitLog(it) }
                emitEvent("upload", JSONObject().put("success", ok))
            }
        }

        @JavascriptInterface
        fun listWorks() {
            scope.launch(Dispatchers.IO) {
                val (ok, works) = api.listWorks()
                emitEvent("works", JSONObject().put("success", ok).put("works", works))
            }
        }

        @JavascriptInterface
        fun deleteWork(id: String) {
            scope.launch(Dispatchers.IO) {
                val ok = api.deleteWork(id)
                emitLog(if (ok) "已删除作品 id=$id" else "删除失败 id=$id")
                val (lOk, works) = api.listWorks()
                emitEvent("works", JSONObject().put("success", lOk).put("works", works))
            }
        }

        @JavascriptInterface
        fun saveToGallery() {
            val png = lastStrictPng ?: return
            scope.launch(Dispatchers.IO) {
                val result = runCatching {
                    val name = "mixue_${System.currentTimeMillis()}.png"
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                        val cv = ContentValues().apply {
                            put(MediaStore.Images.Media.DISPLAY_NAME, name)
                            put(MediaStore.Images.Media.MIME_TYPE, "image/png")
                            put(MediaStore.Images.Media.RELATIVE_PATH, "${Environment.DIRECTORY_PICTURES}/MixueDIY")
                        }
                        val uri = contentResolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, cv)
                            ?: throw IllegalStateException("无法创建相册文件")
                        contentResolver.openOutputStream(uri)?.use { it.write(png) }
                    } else {
                        val dir = File(Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_PICTURES), "MixueDIY")
                        dir.mkdirs()
                        FileOutputStream(File(dir, name)).use { it.write(png) }
                    }
                    "已保存到相册 Pictures/MixueDIY"
                }
                withContext(Dispatchers.Main) {
                    emitEvent(
                        "toast",
                        JSONObject().put("msg", result.getOrElse { "保存失败: ${it.message}" })
                    )
                }
            }
        }

        @JavascriptInterface
        fun openH5() {
            val url = api.h5Url()
            runOnUiThread {
                startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
            }
        }
    }
}
