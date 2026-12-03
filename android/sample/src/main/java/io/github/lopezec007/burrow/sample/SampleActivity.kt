// Everything an app does with Burrow, on one screen: ask (session), be let
// in (connectIntent), call the server with the token, and report a token
// the server refused (invalidate). Plain views, no libraries.
package io.github.lopezec007.burrow.sample

import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.ViewGroup.LayoutParams.MATCH_PARENT
import android.view.ViewGroup.LayoutParams.WRAP_CONTENT
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import io.github.lopezec007.burrow.client.BurrowAuth
import io.github.lopezec007.burrow.client.BurrowSession
import java.net.HttpURLConnection
import java.net.URL
import kotlin.concurrent.thread

class SampleActivity : Activity() {
    private lateinit var appName: EditText
    private lateinit var out: TextView
    private val main = Handler(Looper.getMainLooper())
    private var watch: AutoCloseable? = null
    private var last: BurrowSession.Ok? = null

    private fun burrow() = BurrowAuth(this, appName.text.toString().trim())

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        appName = EditText(this).apply {
            setText(intent.getStringExtra("app") ?: "planner")
            hint = "the app's name on the portal"
            contentDescription = "app"
        }
        out = TextView(this).apply {
            setTextIsSelectable(true)
            contentDescription = "out"
        }
        val column = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(48, 48, 48, 48)
            fitsSystemWindows = true
            addView(appName, MATCH_PARENT, WRAP_CONTENT)
            addView(button("Ask Burrow") { ask() })
            addView(button("Connect with Burrow") { connect() })
            addView(button("Call the server") { callServer() })
            addView(button("Token refused") { refused() })
            addView(out, MATCH_PARENT, WRAP_CONTENT)
        }
        setContentView(ScrollView(this).apply { addView(column) })
    }

    override fun onStart() {
        super.onStart()
        // Told when the account changes: a sign-out in Burrow shows here at once.
        watch = try {
            burrow().observe(main) { show("(Burrow says something changed)"); ask() }
        } catch (_: IllegalArgumentException) {
            null
        }
    }

    override fun onStop() {
        watch?.close()
        watch = null
        super.onStop()
    }

    private fun button(text: String, onClick: () -> Unit) = Button(this).apply {
        this.text = text
        isAllCaps = false
        setOnClickListener { onClick() }
    }

    private fun show(line: String) = main.post { out.text = "$line\n${out.text}" }

    private fun describe(s: BurrowSession): String = when (s) {
        is BurrowSession.Ok -> "ok: ${s.user.name} (id ${s.user.id}${if (s.user.isAdmin) ", admin" else ""}) at ${s.appUrl}, token ${s.token.take(3)}… (${s.token.length} characters)"
        BurrowSession.NotInstalled -> "not installed"
        BurrowSession.SignedOut -> "signed out"
        BurrowSession.NotConnected -> "not connected"
        is BurrowSession.Error -> "error: ${s.message}"
    }

    private fun remember(s: BurrowSession): BurrowSession {
        if (s is BurrowSession.Ok) last = s
        return s
    }

    private fun ask() = thread {
        val s = try { remember(burrow().session()) } catch (e: IllegalArgumentException) { BurrowSession.Error(e.message.orEmpty()) }
        show("session: ${describe(s)}")
    }

    private fun connect() {
        val intent = try { burrow().connectIntent() } catch (e: IllegalArgumentException) { show("error: ${e.message}"); return }
        if (intent == null) show("connect: Burrow is not installed") else startActivityForResult(intent, 1)
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != 1) return
        show(if (resultCode == RESULT_OK) "connect: allowed" else "connect: not allowed")
        if (resultCode == RESULT_OK) ask()
    }

    /** GET <appUrl>api/me with the token: what every Burrow app answers with the user. */
    private fun callServer() = thread {
        val s = last ?: (remember(burrow().session()) as? BurrowSession.Ok)
        if (s == null) {
            show("server: nothing to call with; ask Burrow first")
            return@thread
        }
        show("server: ${get(s)}")
    }

    private fun get(s: BurrowSession.Ok): String = try {
        val c = URL(s.appUrl + "api/me").openConnection() as HttpURLConnection
        try {
            c.connectTimeout = 5000
            c.readTimeout = 5000
            c.instanceFollowRedirects = false
            c.setRequestProperty("Authorization", "Bearer ${s.token}")
            c.setRequestProperty("Accept", "application/json")
            val code = c.responseCode
            val body = (if (code < 400) c.inputStream else c.errorStream)?.bufferedReader()?.use { it.readText() }.orEmpty()
            "HTTP $code ${body.trim().take(200)}"
        } finally {
            c.disconnect()
        }
    } catch (e: Exception) {
        "failed: ${e.message}"
    }

    /** As after a 401: tell Burrow once, and use what it answers. */
    private fun refused() = thread {
        val s = last
        if (s == null) {
            show("invalidate: no token yet; ask Burrow first")
            return@thread
        }
        last = null
        show("invalidate: ${describe(remember(burrow().invalidate(s.token)))}")
    }
}
