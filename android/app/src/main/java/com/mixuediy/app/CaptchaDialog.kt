package com.mixuediy.app

import android.annotation.SuppressLint
import android.app.Dialog
import android.content.Context
import android.graphics.Color
import android.graphics.drawable.ColorDrawable
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.ViewGroup
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView

class CaptchaDialog(
    private val context: Context,
    private val onTicket: (String) -> Unit,
    private val onCancel: () -> Unit
) {
    private var dialog: Dialog? = null
    private var webView: WebView? = null
    private val handler = Handler(Looper.getMainLooper())
    private var delivered = false

    private val initScript = """
        (function(){
          if (window.__mixueCaptchaHooked) return;
          window.__mixueCaptchaHooked = true;
          var real = null;
          try {
            Object.defineProperty(window, 'initAliyunCaptcha', {
              configurable: true,
              get: function(){ return real; },
              set: function(fn){
                real = function(cfg){
                  try {
                    if (cfg && typeof cfg.captchaVerifyCallback === 'function') {
                      var cb = cfg.captchaVerifyCallback;
                      cfg.captchaVerifyCallback = function(res){
                        try {
                          var s = (typeof res === 'string') ? res : JSON.stringify(res);
                          window.__captchaToken = s;
                          if (window.CaptchaBridge) window.CaptchaBridge.onToken(s);
                        } catch(e){}
                        return cb.apply(this, arguments);
                      };
                    }
                  } catch(e){}
                  return fn.apply(this, arguments);
                };
              }
            });
          } catch(e){}
          try { history.back = function(){}; } catch(e){}
          try { history.go = function(){}; } catch(e){}
        })();
    """.trimIndent()

    @SuppressLint("SetJavaScriptEnabled")
    fun show() {
        val root = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(Color.WHITE)
        }

        val header = LinearLayout(context).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(36, 24, 24, 24)
            setBackgroundColor(Color.parseColor("#FAFAFB"))
        }
        val title = TextView(context).apply {
            text = "请手动拖动滑块完成人机验证"
            textSize = 15f
            setTextColor(Color.parseColor("#111827"))
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        }
        val closeBtn = Button(context).apply {
            text = "取消"
            setOnClickListener { dismiss(cancelled = true) }
        }
        header.addView(title)
        header.addView(closeBtn)

        val wv = WebView(context).apply {
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.cacheMode = WebSettings.LOAD_DEFAULT
            settings.mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE
            settings.userAgentString = MixueApi.buildWebViewUA(settings.userAgentString)
            addJavascriptInterface(object {
                @JavascriptInterface
                fun onToken(tok: String) {
                    if (tok.isNotBlank()) {
                        handler.post { deliver(tok) }
                    }
                }
            }, "CaptchaBridge")
            webChromeClient = WebChromeClient()
            webViewClient = object : WebViewClient() {
                override fun onPageStarted(view: WebView?, url: String?, favicon: android.graphics.Bitmap?) {
                    view?.evaluateJavascript(initScript, null)
                }

                override fun onPageFinished(view: WebView?, url: String?) {
                    view?.evaluateJavascript(initScript, null)
                    view?.evaluateJavascript(
                        "(function(){try{localStorage.removeItem('captchaVerifyParam');}catch(e){} try{window.__captchaToken=null;}catch(e){}})();",
                        null
                    )
                }

                override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                    return false
                }
            }
        }
        webView = wv

        root.addView(header)
        root.addView(wv)

        val dlg = Dialog(context, android.R.style.Theme_DeviceDefault_Light_NoActionBar).apply {
            setContentView(root)
            window?.setBackgroundDrawable(ColorDrawable(Color.WHITE))
            window?.setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
            setOnCancelListener { dismiss(cancelled = true) }
        }
        dialog = dlg
        dlg.show()

        wv.loadUrl(MixueApi.H5_CAPTCHA_URL)
        startPolling()
    }

    private fun startPolling() {
        val poll = object : Runnable {
            override fun run() {
                if (delivered || dialog?.isShowing != true) return
                webView?.evaluateJavascript(
                    "(function(){try{return localStorage.getItem('captchaVerifyParam') || window.__captchaToken || '';}catch(e){return '';}})();"
                ) { raw ->
                    if (!delivered && raw != null && raw != "null" && raw != "\"\"") {
                        val cleaned = unquoteJsString(raw)
                        if (cleaned.length > 20) {
                            deliver(cleaned)
                            return@evaluateJavascript
                        }
                    }
                    handler.postDelayed(this, 350)
                }
            }
        }
        handler.postDelayed(poll, 1200)
    }

    private fun unquoteJsString(raw: String): String {
        return runCatching {
            org.json.JSONArray("[$raw]").getString(0)
        }.getOrDefault(raw.trim('"'))
    }

    private fun deliver(ticket: String) {
        if (delivered) return
        delivered = true
        cleanup()
        onTicket(ticket)
    }

    fun dismiss(cancelled: Boolean) {
        if (delivered) return
        delivered = true
        cleanup()
        if (cancelled) onCancel()
    }

    private fun cleanup() {
        handler.removeCallbacksAndMessages(null)
        runCatching { webView?.destroy() }
        webView = null
        runCatching { dialog?.dismiss() }
        dialog = null
    }
}
