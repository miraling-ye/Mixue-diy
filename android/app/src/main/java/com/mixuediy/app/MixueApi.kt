package com.mixuediy.app

import android.os.Build
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.net.CookieHandler
import java.net.CookieManager
import java.net.CookiePolicy
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.security.MessageDigest

class MixueApi {
    companion object {
        const val SALT = "c274bac6493544b89d9c4f9d8d542b84"
        const val BASE_API = "https://mxsa.mxbc.net/api"
        const val H5_ORIGIN = "https://mxsa-h5.mxbc.net"
        const val H5_CUP_BASE = "https://mxsa-h5.mxbc.net/#/cup-sticker"
        const val H5_CAPTCHA_URL = "https://mxsa-h5.mxbc.net/#/captcha?id=1ok2es7s&h5Jump=1"
        const val MIXUE_UA_SUFFIX = "mxsa_mxbc"

        // App-family contract template (same as core/app_contract.json)
        const val CONTRACT_APP_ID = "ba660596c1d911ebabac005056883e3e"
        const val CONTRACT_T = 1797628072835L
        const val CONTRACT_SIGN = "zubTWhfMdFjPxqIA6iIBmSOIC3o1ePGB2HISjYkOZaZ2yn8lwDNWz72QUxiZgFfzckMBNQojalt6us7Jypw56Y5texUMxumB1zth__YXWqeJVpCI13XZiLSrlSrQFUXSRbsx5SUegPaPCYpefwS60664Aw54crbjS67plVwWEXs7xD_0UzCX5liwbAZmIHsogCG2Vi3JcLo3RndC3ak_7iTW3MV4B52E6zFziuVXKIs2tG4he3Mp9Ll7SEgZWPU0aQDkWIweYg6q6uWVB3iTqfyGh_XniDrhniOHYZcp6Sig5KYXqJ6lZwPN7soqDjMMpqN5r1Y0espPB82jp5vL9A=="

        // Dynamically build Mixue App native UA from current device (e.g. "XIAOMI 24031PN0DC Android15 API35")
        fun deviceAppUserAgent(): String {
            val brand = (Build.BRAND ?: "ANDROID").uppercase()
            val model = Build.MODEL ?: "DEVICE"
            val release = Build.VERSION.RELEASE ?: "14"
            return "$brand $model Android$release API${Build.VERSION.SDK_INT}"
        }

        // Preserve current device's real WebView UA and append Mixue App WebView marker "mxsa_mxbc"
        fun buildWebViewUA(nativeUA: String?): String {
            val base = (nativeUA ?: "").trim()
            if (base.isEmpty()) {
                val model = Build.MODEL ?: "Android"
                val release = Build.VERSION.RELEASE ?: "14"
                return "Mozilla/5.0 (Linux; Android $release; $model; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0.0.0 Mobile Safari/537.36$MIXUE_UA_SUFFIX"
            }
            return if (base.endsWith(MIXUE_UA_SUFFIX)) base else "$base$MIXUE_UA_SUFFIX"
        }
    }

    private val cookieManager = CookieManager(null, CookiePolicy.ACCEPT_ALL)

    @Volatile
    var webViewUA: String = buildWebViewUA(null)

    @Volatile
    var token: String = ""

    @Volatile
    var cid: String = ""

    @Volatile
    var phone: String = ""

    init {
        CookieHandler.setDefault(cookieManager)
    }

    fun h5Url(): String {
        val enc = { s: String -> URLEncoder.encode(s, "UTF-8") }
        return "$H5_CUP_BASE?accessToken=${enc(token)}&platform=weixin&cid=${enc(cid)}&needToken=2&source=checkout&category=custom&orderType=1"
    }

    fun sign(params: Map<String, Any?>): String {
        val keys = params.keys.filter { it != "sign" && keepValue(params[it]) }.sorted()
        val qs = keys.joinToString("&") { k -> "$k=${serializeValue(params[k])}" }
        val md5 = MessageDigest.getInstance("MD5").digest((qs + SALT).toByteArray(Charsets.UTF_8))
        return md5.joinToString("") { "%02x".format(it) }
    }

    private fun keepValue(v: Any?): Boolean = when (v) {
        null -> false
        is Boolean -> v
        is String -> v.isNotEmpty()
        is Number -> true
        else -> true
    }

    private fun serializeValue(v: Any?): String = when (v) {
        is Boolean -> if (v) "true" else "false"
        is JSONObject, is JSONArray -> v.toString()
        else -> v.toString()
    }

    fun buildParams(extra: Map<String, Any?> = emptyMap()): MutableMap<String, Any?> {
        val map = LinkedHashMap<String, Any?>(extra)
        map["s"] = 2
        map["stamp"] = System.currentTimeMillis()
        map["sign"] = sign(map)
        return map
    }

    data class HttpResult(val status: Int, val body: String, val headers: Map<String, List<String>>)

    private fun openConn(urlStr: String, method: String): HttpURLConnection {
        val conn = (URL(urlStr).openConnection() as HttpURLConnection)
        conn.requestMethod = method
        conn.connectTimeout = 20000
        conn.readTimeout = 30000
        conn.instanceFollowRedirects = true
        return conn
    }

    private fun readStream(conn: HttpURLConnection): HttpResult {
        val code = conn.responseCode
        val stream = if (code in 200..399) conn.inputStream else conn.errorStream
        val text = stream?.use { BufferedReader(InputStreamReader(it, Charsets.UTF_8)).readText() } ?: ""
        return HttpResult(code, text, conn.headerFields ?: emptyMap())
    }

    private fun deriveCid(jwt: String): String {
        if (jwt.isEmpty()) return ""
        return runCatching {
            val seg = jwt.split(".").getOrNull(1) ?: return ""
            val decoded = Base64.decode(seg, Base64.URL_SAFE or Base64.NO_WRAP or Base64.NO_PADDING)
            val sub = JSONObject(String(decoded, Charsets.UTF_8)).optString("sub", "").trim()
            for (pref in listOf("wxmini_", "phone_", "wx_")) {
                if (sub.startsWith(pref)) return sub.removePrefix(pref)
            }
            if (sub.all { it.isDigit() }) sub else ""
        }.getOrDefault("")
    }

    private fun effectiveCid(): String = cid.ifEmpty { deriveCid(token) }

    private fun applyEnvelopeHeaders(conn: HttpURLConnection, withJsonContentType: Boolean) {
        conn.setRequestProperty("Accept", "application/json, text/plain, */*")
        conn.setRequestProperty("Accept-Language", "zh-CN")
        conn.setRequestProperty("Origin", H5_ORIGIN)
        conn.setRequestProperty("Referer", "$H5_ORIGIN/")
        conn.setRequestProperty("Sec-Fetch-Site", "same-site")
        conn.setRequestProperty("Sec-Fetch-Mode", "cors")
        conn.setRequestProperty("Sec-Fetch-Dest", "empty")
        conn.setRequestProperty("User-Agent", webViewUA)
        if (withJsonContentType) {
            conn.setRequestProperty("Content-Type", "application/json;charset=UTF-8")
        }
        val c = effectiveCid()
        if (c.isNotEmpty()) conn.setRequestProperty("x-ssos-cid", c)
        if (token.isNotEmpty()) conn.setRequestProperty("Access-Token", token)
    }

    fun getSigned(path: String, extra: Map<String, Any?> = emptyMap()): HttpResult {
        val p = buildParams(extra)
        val qs = p.keys.sorted().joinToString("&") { k -> "$k=${serializeValue(p[k])}" }
        val conn = openConn("$BASE_API$path?$qs", "GET")
        applyEnvelopeHeaders(conn, false)
        return try {
            readStream(conn)
        } finally {
            conn.disconnect()
        }
    }

    fun postSigned(path: String, extra: Map<String, Any?>, retries: Int = 3, keyOrder: List<String>? = null): HttpResult {
        val p = buildParams(extra)
        val json = JSONObject()
        if (keyOrder != null) {
            for (k in keyOrder) {
                if (p.containsKey(k)) json.put(k, p[k])
            }
        }
        for ((k, v) in p) {
            if (!json.has(k)) json.put(k, v)
        }
        val payload = json.toString().toByteArray(Charsets.UTF_8)

        var last = HttpResult(0, "", emptyMap())
        for (attempt in 0 until retries) {
            val conn = openConn("$BASE_API$path", "POST")
            conn.doOutput = true
            applyEnvelopeHeaders(conn, true)
            try {
                conn.outputStream.use { it.write(payload) }
                last = readStream(conn)
            } finally {
                conn.disconnect()
            }
            val waf = last.status == 405 || last.body.contains("invalid token") || last.body.lowercase().contains("<!doctype")
            if (!waf) return last
            if (attempt < retries - 1) Thread.sleep((3000L * (attempt + 1)))
        }
        return last
    }

    fun sendSmsWithAppContract(phoneNum: String, ticket: String): Pair<String, String> {
        val body = JSONObject().apply {
            put("mobilePhone", phoneNum)
            put("t", CONTRACT_T)
            put("appId", CONTRACT_APP_ID)
            put("sign", CONTRACT_SIGN)
            put("captchaVerifyParam", ticket)
        }
        val conn = openConn("$BASE_API/v1/app/captchaSms", "POST")
        conn.doOutput = true
        conn.setRequestProperty("app", "mxbc")
        conn.setRequestProperty("appchannel", "mxbc")
        conn.setRequestProperty("appversion", "3.3.67")
        conn.setRequestProperty("User-Agent", deviceAppUserAgent())
        conn.setRequestProperty("Accept", "*/*")
        conn.setRequestProperty("Content-Type", "application/json; charset=UTF-8")
        val res = try {
            conn.outputStream.use { it.write(body.toString().toByteArray(Charsets.UTF_8)) }
            readStream(conn)
        } finally {
            conn.disconnect()
        }
        val obj = runCatching { JSONObject(res.body) }.getOrNull()
        val code = if (obj != null && obj.has("code") && !obj.isNull("code")) obj.optInt("code", -1) else -1
        val verdict = when {
            code == 0 -> "sent"
            (obj?.optString("msg") ?: "").contains("人机验证") -> "verify_failed"
            else -> "error"
        }
        return verdict to "HTTP ${res.status} ${res.body.take(180)}"
    }

    fun loginWithSms(phoneNum: String, smsCode: String): Pair<Boolean, String> {
        val res = postSigned("/v1/app/login", mapOf("mobilePhone" to phoneNum, "captcha" to smsCode), retries = 4)
        val obj = runCatching { JSONObject(res.body) }.getOrNull()
            ?: return false to "响应解析失败 (HTTP ${res.status})"
        val code = if (obj.has("code") && !obj.isNull("code")) obj.optInt("code", -1) else -1
        if (code != 0) {
            val msg = obj.optString("msg").replace("<br>", " ").trim()
            return false to (msg.ifEmpty { "code=$code" })
        }
        val data = obj.optJSONObject("data")
        var tok = ""
        if (data != null) {
            for (k in listOf("accessToken", "access_token", "token")) {
                val v = data.optString(k, "")
                if (v.length > 12) { tok = v; break }
            }
        }
        if (tok.isEmpty()) {
            tok = res.headers.entries.firstOrNull { it.key.equals("Access-Token", true) || it.key.equals("Token", true) }
                ?.value?.firstOrNull().orEmpty()
        }
        if (tok.isEmpty()) return false to "响应里未找到 Access-Token"

        var c = ""
        if (data != null) {
            for (k in listOf("cid", "xSsosCid", "x-ssos-cid")) {
                val v = data.optString(k, "")
                if (v.isNotEmpty()) { c = v; break }
            }
        }
        if (c.isEmpty()) {
            c = res.headers.entries.firstOrNull { it.key.equals("x-ssos-cid", true) }
                ?.value?.firstOrNull().orEmpty()
        }

        token = tok
        cid = c
        phone = phoneNum
        return true to "登录成功（Access-Token ${tok.length} 字符，仅存内存）"
    }

    fun listWorks(): Pair<Boolean, JSONArray> {
        if (token.isEmpty()) return false to JSONArray()
        val res = getSigned("/v1/cupsticker/work/list")
        val obj = runCatching { JSONObject(res.body) }.getOrNull() ?: return false to JSONArray()
        if (res.status != 200 || obj.optInt("code", -1) != 0) return false to JSONArray()
        return true to (obj.optJSONArray("data") ?: JSONArray())
    }

    fun deleteWork(id: String): Boolean {
        val res = postSigned("/v1/cupsticker/work/delete", mapOf("id" to id), retries = 2)
        val obj = runCatching { JSONObject(res.body) }.getOrNull() ?: return false
        return res.status == 200 && obj.optInt("code", -1) == 0 && obj.opt("data") != false
    }

    private fun getBytes(urlStr: String): Pair<Int, ByteArray> {
        val conn = openConn(urlStr, "GET")
        return try {
            val code = conn.responseCode
            val bytes = (if (code in 200..399) conn.inputStream else conn.errorStream)?.use { it.readBytes() } ?: ByteArray(0)
            code to bytes
        } finally {
            conn.disconnect()
        }
    }

    private fun putBytes(urlStr: String, data: ByteArray): Pair<Int, String> {
        val conn = openConn(urlStr, "PUT")
        conn.doOutput = true
        conn.setRequestProperty("Content-Type", "")
        conn.setRequestProperty("Origin", H5_ORIGIN)
        conn.setRequestProperty("Referer", "$H5_ORIGIN/")
        conn.setRequestProperty("User-Agent", webViewUA)
        return try {
            conn.outputStream.use { it.write(data) }
            val res = readStream(conn)
            res.status to res.body
        } finally {
            conn.disconnect()
        }
    }

    fun uploadAndVerify(rawPngData: ByteArray, cleanup: Boolean, log: (String) -> Unit): Boolean {
        if (token.isEmpty()) {
            log("未登录，请先在账号区完成短信登录")
            return false
        }
        val pngData = Png1Bit.refreshExif(rawPngData)
        log("[0] 已刷新 PNG eXIf 时间戳为当前时刻")
        val localSha = Png1Bit.sha256Hex(pngData)
        log("待上传: ${pngData.size} bytes sha256=${localSha.take(12)}…")

        val (okFmt, notes) = Png1Bit.checkFormat(pngData)
        notes.forEach { log("  $it") }
        if (!okFmt) {
            log("格式自检未通过，拒绝上传")
            return false
        }

        // 0.5) Activity switch pre-check (permitWork)
        val cfgRes = getSigned("/v1/cupsticker/config")
        val cfgData = runCatching { JSONObject(cfgRes.body).optJSONObject("data") }.getOrNull()
        if (cfgData != null && cfgData.has("permitWork") && !cfgData.isNull("permitWork")) {
            val pw = cfgData.opt("permitWork")?.toString().orEmpty()
            log("[0.5] 活动配置: permitWork=$pw status=${cfgData.opt("status")} ${cfgData.optString("marketingName", "")}")
            if (pw != "1") {
                log("服务端当前暂不支持创作作品 (permitWork=$pw)，已停止上传")
                return false
            }
        }

        // 1) getSignedUrl
        val sigRes = getSigned("/v1/file/getSignedUrl", mapOf("fileName" to "cup-sticker-preview.png", "scene" to 2))
        val sigObj = runCatching { JSONObject(sigRes.body) }.getOrNull()
        val signedUrl = sigObj?.optString("data", "").orEmpty()
        if (sigRes.status != 200 || signedUrl.isEmpty()) {
            log("[1] getSignedUrl 失败: HTTP ${sigRes.status} ${sigRes.body.take(120)}")
            return false
        }
        val imageUrl = signedUrl.substringBefore("?")
        log("[1] getSignedUrl PASS")

        // 2) PUT (L1a)
        val (putStatus, _) = putBytes(signedUrl, pngData)
        val okPut = putStatus in listOf(200, 201, 204)
        log("[2] PUT HTTP $putStatus -> L1a ${if (okPut) "PASS" else "FAIL"}")
        if (!okPut) return false

        // 3) GET back (L1b)
        val (getStatus, back) = getBytes(imageUrl)
        val okL1b = getStatus == 200 && Png1Bit.sha256Hex(back) == localSha
        log("[3] 回读对象 HTTP $getStatus -> L1b ${if (okL1b) "PASS" else "FAIL"}")

        // 4) work/save (L2)
        val saveRes = postSigned(
            "/v1/cupsticker/work/save",
            mapOf("imageUrl" to imageUrl),
            retries = 2,
            keyOrder = listOf("imageUrl", "sign", "s", "stamp")
        )
        val saveObj = runCatching { JSONObject(saveRes.body) }.getOrNull()
        val okSave = saveRes.status == 200 && saveObj?.optInt("code", -1) == 0
        var workId = saveObj?.opt("data")?.toString().orEmpty()
        val saveMsg = saveObj?.optString("msg", "").orEmpty()
        if (!okSave && saveMsg.isNotEmpty()) {
            log("[4] work/save HTTP ${saveRes.status} code=${saveObj?.opt("code")} msg=$saveMsg -> L2 FAIL")
        } else {
            log("[4] work/save HTTP ${saveRes.status} id=$workId -> L2 ${if (okSave) "PASS" else "FAIL"}")
        }

        // 5) work/list (L3)
        val (listOk, works) = listWorks()
        var hitUrl = ""
        for (idx in 0 until works.length()) {
            val w = works.optJSONObject(idx) ?: continue
            val u = w.optString("imageUrl", "")
            if (u.substringBefore("?") == imageUrl) {
                hitUrl = u
                if (workId.isEmpty()) workId = w.optString("id", "")
                break
            }
        }
        val okL3 = listOk && hitUrl.isNotEmpty()
        log("[5] work/list 作品数 ${works.length()} -> L3 ${if (okL3) "PASS" else "FAIL"}")

        // 6) Download work image (L4)
        val okL4 = if (hitUrl.isNotEmpty()) {
            val (wSt, wBytes) = getBytes(hitUrl)
            val match = wSt == 200 && Png1Bit.sha256Hex(wBytes) == localSha
            log("[6] 下载作品图 HTTP $wSt -> L4 ${if (match) "PASS" else "FAIL"}")
            match
        } else {
            log("[6] L4 SKIP")
            false
        }

        // 7) Optional cleanup
        var okClean = true
        if (cleanup && workId.isNotEmpty()) {
            okClean = deleteWork(workId)
            log("[7] work/delete id=$workId -> CLEANUP ${if (okClean) "PASS" else "FAIL"}")
        }

        val allOk = okPut && okL1b && okSave && okL3 && okL4 && okClean
        log(if (allOk) "=== 上传结束：全部校验通过 ===" else "=== 上传结束：存在未通过项 ===")
        return allOk
    }
}
