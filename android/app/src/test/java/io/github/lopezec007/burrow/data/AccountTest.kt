// The account's rules, against a stand-in portal that speaks the device API
// of docs/design.md: who is told what, when the portal is asked, and what
// survives a session's end.
package io.github.lopezec007.burrow.data

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

/** Not encryption: the tests are about the account, and the keystore is the phone's. */
private object PlainBox : SecretBox {
    override fun seal(plain: ByteArray) = plain.reversedArray()
    override fun open(sealed: ByteArray) = sealed.reversedArray()
}

/** A portal with two users, two apps and the device endpoints. */
private class FakePortal : Dispatcher() {
    val passwords = mapOf(1L to "alex", 2L to "jordan")
    val names = mapOf(1L to "Alex", 2L to "Jordan")
    val apps = mutableListOf("planner", "tracker")

    /** device token -> user id */
    val devices = mutableMapOf<String, Long>()
    /** app token -> (device token, app) */
    val appTokens = mutableMapOf<String, Pair<String, String>>()
    val seen = mutableListOf<String>()
    private var n = 0
    var burrow = true

    private fun json(code: Int, body: String) = MockResponse().setResponseCode(code).setHeader("Content-Type", "application/json").setBody(body)
    private fun err(code: Int, msg: String) = json(code, """{"error":"$msg"}""")
    private fun user(id: Long) = """{"id":$id,"name":"${names[id]}","color":null,"is_admin":${id == 1L}}"""

    override fun dispatch(request: RecordedRequest): MockResponse {
        val path = request.path.orEmpty()
        seen += "${request.method} $path"
        val bearer = request.getHeader("Authorization")?.removePrefix("Bearer ")
        if (path == "/api/session") {
            if (!burrow) return MockResponse().setBody("<html>a router</html>")
            return json(200, """{"user":null,"users":[{"id":1,"name":"Alex","color":"#4e79a7","has_password":true},{"id":2,"name":"Jordan","color":null,"has_password":true}],"first_user":false,"burrow":{"version":"0.6.0","date":"2026-12-03","build":"test"}}""")
        }
        if (request.method == "POST" && path == "/api/auth/device") {
            val body = Json.parseToJsonElement(request.body.readUtf8()).jsonObject
            val id = body["user_id"]!!.jsonPrimitive.long
            if (passwords[id] != body["password"]!!.jsonPrimitive.content) return err(401, "wrong password")
            val token = "bd_${++n}"
            devices[token] = id
            return json(201, """{"token":"$token","device":{"id":$n,"name":"${body["name"]!!.jsonPrimitive.content}","created_utc":"2026-12-03 10:00:00","last_seen_utc":"2026-12-03 10:00:00","apps":[]},"user":${user(id)}}""")
        }
        if (path.startsWith("/api/device")) {
            val id = devices[bearer] ?: return err(401, "not signed in")
            return when {
                request.method == "GET" && path == "/api/device" -> json(
                    200,
                    """{"device":{"id":1,"name":"Pixel"},"user":${user(id)},"apps":[${apps.joinToString(",") { """{"name":"$it","title":"${it.replaceFirstChar(Char::uppercase)}","description":"","href":"/$it/","icon":"","up":true,"version":"1.0.0"}""" }}],"burrow":{"version":"0.6.0"}}""",
                )
                request.method == "DELETE" && path == "/api/device" -> {
                    devices.remove(bearer)
                    appTokens.entries.removeIf { it.value.first == bearer }
                    MockResponse().setResponseCode(204)
                }
                request.method == "POST" && path == "/api/device/tokens" -> {
                    val app = Json.parseToJsonElement(request.body.readUtf8()).jsonObject["app"]!!.jsonPrimitive.content
                    if (app !in apps) return err(404, "no such app")
                    appTokens.entries.removeIf { it.value == bearer to app }
                    val t = "ba_${++n}"
                    appTokens[t] = bearer!! to app
                    json(200, """{"app":"$app","token":"$t"}""")
                }
                request.method == "DELETE" && path.startsWith("/api/device/tokens/") -> {
                    val app = path.removePrefix("/api/device/tokens/")
                    appTokens.entries.removeIf { it.value == bearer to app }
                    MockResponse().setResponseCode(204)
                }
                else -> err(404, "no such API endpoint")
            }
        }
        return err(404, "no such API endpoint")
    }

    /** As the portal's Account page does: the device and its tokens are gone. */
    fun signOutEverything() {
        devices.clear()
        appTokens.clear()
    }
}

class AccountTest {
    @get:Rule val tmp = TemporaryFolder()
    private val server = MockWebServer()
    private val portal = FakePortal()
    private lateinit var file: File
    private lateinit var account: Account
    private var changes = 0

    private val planner = "io.github.lopezec007.planner"
    private val cert = "aa11"

    @Before fun setUp() {
        server.dispatcher = portal
        server.start()
        file = File(tmp.root, "account")
        account = open()
    }

    @After fun tearDown() {
        server.shutdown()
    }

    private fun open() = Account(Vault(file, PlainBox), PortalApi(), now = { 1_000L }).also { it.onChange = { changes++ } }

    private fun signIn(user: Long = 1, password: String = "alex") {
        val probe = account.probe(server.url("/").toString(), allowCleartext = true)
        account.signIn(probe.url, user, password, "Pixel")
    }

    private fun requests(prefix: String) = portal.seen.count { it.startsWith(prefix) }

    // ---- signing in

    @Test fun `the portal says who can log in`() {
        val probe = account.probe(server.url("/").toString(), allowCleartext = true)
        assertEquals(listOf("Alex", "Jordan"), probe.users.map { it.name })
        assertEquals("0.6.0", probe.version)
    }

    @Test fun `something that is not Burrow is told apart`() {
        portal.burrow = false
        try {
            account.probe(server.url("/").toString(), allowCleartext = true)
            fail("probed something that is not Burrow")
        } catch (e: AccountException) {
            assertTrue(e.message!!.contains("not as a Burrow portal"))
        }
    }

    @Test fun `plain http is refused where it is not allowed`() {
        try {
            account.probe(server.url("/").toString(), allowCleartext = false)
            fail("probed over plain http")
        } catch (e: AccountException) {
            assertTrue(e.message!!.contains("https"))
        }
        assertEquals(0, portal.seen.size)
    }

    @Test fun `signing in keeps the phone's token and the user, and lists the apps`() {
        signIn()
        val s = account.state.value
        assertTrue(s.signedIn)
        assertEquals("Alex", s.user?.name)
        assertTrue(s.user!!.isAdmin)
        assertEquals("Pixel", s.deviceName)
        assertEquals(listOf("planner", "tracker"), s.apps.map { it.name })
        assertEquals(server.url("/").toString(), s.portalUrl)
        assertTrue(changes > 0)
        // And it is still there for the next process.
        assertEquals(s, open().state.value)
    }

    @Test fun `a wrong password signs nobody in`() {
        try {
            signIn(password = "nope")
            fail("signed in with a wrong password")
        } catch (e: AccountException) {
            assertEquals("Wrong password", e.message)
        }
        assertFalse(account.state.value.signedIn)
    }

    @Test fun `a portal without the device endpoint is said to be too old`() {
        val probe = account.probe(server.url("/").toString(), allowCleartext = true)
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest) = MockResponse().setResponseCode(404).setBody("""{"error":"no such API endpoint: POST /api/auth/device"}""")
        }
        try {
            account.signIn(probe.url, 1, "alex", "Pixel")
            fail("signed in to a portal that cannot")
        } catch (e: AccountException) {
            assertTrue(e.message!!.contains("0.6.0"))
        }
    }

    // ---- what apps are told

    @Test fun `an app is told nothing until the user lets it in`() {
        assertEquals(Answer.SignedOut, account.session(planner, cert, "planner"))
        signIn()
        assertEquals(Answer.NotConnected, account.session(planner, cert, "planner"))
        assertEquals(0, requests("POST /api/device/tokens"))
    }

    @Test fun `letting an app in gets its token, which is then answered without asking the portal`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        assertEquals(1, requests("POST /api/device/tokens"))
        val a = account.session(planner, cert, "planner") as Answer.Ok
        assertEquals(server.url("/planner/").toString(), a.appUrl)
        assertEquals(server.url("/").toString(), a.portalUrl)
        assertEquals("Alex", a.user.name)
        assertEquals("planner", portal.appTokens[a.token]?.second)
        assertEquals(a, account.session(planner, cert, "planner"))
        assertEquals(1, requests("POST /api/device/tokens"))
        val g = account.state.value.grants.single()
        assertEquals(Grant(planner, cert, "Planner", "planner", 1_000L), g)
    }

    @Test fun `being let in is for one app on the portal and for one signature`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        // Another app of the portal: not what the user allowed.
        assertEquals(Answer.NotConnected, account.session(planner, cert, "tracker"))
        // Another package.
        assertEquals(Answer.NotConnected, account.session("com.example.other", cert, "planner"))
        // The same package name signed by someone else, or unreadable.
        assertEquals(Answer.NotConnected, account.session(planner, "bb22", "planner"))
        assertEquals(Answer.NotConnected, account.session(planner, null, "planner"))
    }

    @Test fun `an app the portal does not have cannot be connected`() {
        signIn()
        try {
            account.connect(planner, cert, "Planner", "nosuch")
            fail("connected to an app that is not there")
        } catch (e: AccountException) {
            assertTrue(e.message!!.contains("no app called \"nosuch\""))
        }
        assertTrue(account.state.value.grants.isEmpty())
    }

    @Test fun `a refused token is replaced once`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        val first = (account.session(planner, cert, "planner") as Answer.Ok).token
        val second = (account.invalidate(planner, cert, "planner", first) as Answer.Ok).token
        assertNotEquals(first, second)
        assertFalse(first in portal.appTokens)
        // Reporting the old one again changes nothing: the newer one stands.
        assertEquals(second, (account.invalidate(planner, cert, "planner", first) as Answer.Ok).token)
        assertEquals(2, requests("POST /api/device/tokens"))
        // And only someone let in may report anything.
        assertEquals(Answer.NotConnected, account.invalidate("com.example.other", cert, "planner", second))
        assertEquals(second, (account.session(planner, cert, "planner") as Answer.Ok).token)
    }

    @Test fun `when the portal has signed the phone out the apps are told so, and the user's choices are kept`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        val token = (account.session(planner, cert, "planner") as Answer.Ok).token
        portal.signOutEverything()

        assertEquals(Answer.SignedOut, account.invalidate(planner, cert, "planner", token))
        val s = account.state.value
        assertFalse(s.signedIn)
        assertTrue(s.ended)
        assertEquals("Alex", s.user?.name)
        assertEquals(1, s.grants.size)
        assertTrue(s.appTokens.isEmpty())
        assertEquals(Answer.SignedOut, account.session(planner, cert, "planner"))

        // The same user comes back: the app is still let in, with a new token.
        signIn()
        assertFalse(account.state.value.ended)
        val again = account.session(planner, cert, "planner") as Answer.Ok
        assertNotEquals(token, again.token)
    }

    @Test fun `refreshing notices that the phone was signed out`() {
        signIn()
        portal.signOutEverything()
        account.refresh()
        assertTrue(account.state.value.ended)
        assertFalse(account.state.value.signedIn)
    }

    @Test fun `someone else signing in starts with no apps let in`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        portal.signOutEverything()
        account.refresh()
        signIn(user = 2, password = "jordan")
        assertEquals("Jordan", account.state.value.user?.name)
        assertTrue(account.state.value.grants.isEmpty())
        assertEquals(Answer.NotConnected, account.session(planner, cert, "planner"))
    }

    @Test fun `the portal being away is an error, not a sign-out`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        val token = (account.session(planner, cert, "planner") as Answer.Ok).token
        server.shutdown()
        // What is held is still answered.
        assertEquals(token, (account.session(planner, cert, "planner") as Answer.Ok).token)
        // What needs the portal says it could not be reached, and nothing is lost.
        val a = account.invalidate(planner, cert, "planner", token)
        assertTrue(a is Answer.Error && a.message.contains("could not be reached"))
        assertTrue(account.state.value.signedIn)
        assertEquals(1, account.state.value.grants.size)
    }

    // ---- taking it back

    @Test fun `disconnecting revokes the token unless another app shares it`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        account.connect("$planner.debug", cert, "Planner (debug)", "planner")
        assertEquals(1, requests("POST /api/device/tokens"))
        val token = (account.session(planner, cert, "planner") as Answer.Ok).token

        account.disconnect(planner, "planner")
        assertEquals(Answer.NotConnected, account.session(planner, cert, "planner"))
        assertTrue(token in portal.appTokens)
        assertEquals(token, (account.session("$planner.debug", cert, "planner") as Answer.Ok).token)

        account.disconnect("$planner.debug", "planner")
        assertFalse(token in portal.appTokens)
        assertTrue(account.state.value.appTokens.isEmpty())
        assertTrue(account.state.value.grants.isEmpty())
    }

    @Test fun `signing out tells the portal and forgets everything but the address`() {
        signIn()
        account.connect(planner, cert, "Planner", "planner")
        assertTrue(account.signOut())
        assertTrue(portal.devices.isEmpty())
        assertTrue(portal.appTokens.isEmpty())
        val s = account.state.value
        assertEquals(State(portalUrl = server.url("/").toString()), s)
        assertEquals(Answer.SignedOut, account.session(planner, cert, "planner"))
        assertEquals(s, open().state.value)
    }

    @Test fun `signing out without the portal still signs out here, and says so`() {
        signIn()
        server.shutdown()
        assertFalse(account.signOut())
        assertFalse(account.state.value.signedIn)
    }

    @Test fun `a file that cannot be read is an empty account`() {
        signIn()
        file.writeBytes(byteArrayOf(1, 2, 3))
        assertEquals(State(), open().state.value)
    }
}
