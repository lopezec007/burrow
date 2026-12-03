// The account on this phone and everything done with it: signing in and
// out, letting apps in, and answering them when they ask who is signed in
// and for their token. One of these exists per process; the screens and the
// provider (which other apps call) both go through it.
//
// Every operation takes the lock, including the ones that talk to the
// portal, so two apps asking at once make one request after the other and
// see the same account. The calls block: the provider calls them on a binder
// thread, the screens from Dispatchers.IO.
package io.github.lopezec007.burrow.data

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import java.io.IOException
import java.net.ConnectException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import java.util.concurrent.locks.ReentrantLock
import javax.net.ssl.SSLHandshakeException
import javax.net.ssl.SSLPeerUnverifiedException
import kotlin.concurrent.withLock

/** What an app that asks is told (the provider turns it into the contract's Bundle). */
sealed interface Answer {
    data class Ok(val portalUrl: String, val appUrl: String, val token: String, val user: User) : Answer
    data object SignedOut : Answer
    data object NotConnected : Answer
    data class Error(val message: String) : Answer
}

/** A portal that answered, and who can log in to it. */
data class Probe(val url: String, val users: List<LoginUserDto>, val version: String, val firstUser: Boolean)

/** Something the user is to be told, in words fit for the screen. */
class AccountException(message: String) : Exception(message)

class Account(
    private val vault: Vault,
    private val api: PortalApi,
    private val now: () -> Long = System::currentTimeMillis,
) {
    private val lock = ReentrantLock()
    private val _state = MutableStateFlow(vault.load())
    val state: StateFlow<State> = _state

    /** Called (on whichever thread made the change) when what apps are told may have changed. */
    @Volatile var onChange: () -> Unit = {}

    private fun update(next: State, notify: Boolean = true) {
        if (next == _state.value) return
        vault.save(next)
        _state.value = next
        if (notify) onChange()
    }

    private fun base(s: State): String = s.portalUrl.ifEmpty { throw AccountException("Burrow's address was lost: sign in again") }

    // ---------------------------------------------------------------- signing in and out

    /** Asks the portal at [address] who can log in. */
    fun probe(address: String, allowCleartext: Boolean): Probe {
        val url = when (val p = PortalUrl.parse(address, allowCleartext)) {
            is PortalUrl.Parsed.Bad -> throw AccountException(p.why)
            is PortalUrl.Parsed.Ok -> p.url
        }
        val info = try {
            api.sessionInfo(url)
        } catch (e: ApiException) {
            throw AccountException(unreachable(NotBurrowException()))
        } catch (e: IOException) {
            throw AccountException(unreachable(e))
        }
        return Probe(url, info.users, info.burrow?.version.orEmpty(), info.firstUser)
    }

    /**
     * Signs this phone in. The apps let in before stay let in when it is
     * the same user on the same portal coming back after the session ended;
     * anyone else starts with none.
     */
    fun signIn(url: String, userId: Long, password: String, deviceName: String) = lock.withLock {
        val name = deviceName.trim().take(DEVICE_NAME_MAX).ifEmpty { "Phone" }
        val signed = try {
            api.signIn(url, userId, password, name)
        } catch (e: ApiException) {
            throw AccountException(
                when (e.code) {
                    // A portal from before 0.6.0 has no such endpoint.
                    404, 405 -> "This Burrow cannot sign phones in yet: update it to 0.6.0 or later (Updates, in the browser)"
                    else -> e.message.orEmpty().replaceFirstChar { it.uppercase() }
                },
            )
        } catch (e: IOException) {
            throw AccountException(unreachable(e))
        }
        val old = _state.value
        val same = old.portalUrl == url && old.user?.id == signed.user.id
        update(
            State(
                portalUrl = url,
                deviceToken = signed.token,
                deviceName = signed.device.name.ifBlank { name },
                user = signed.user.toUser(),
                grants = if (same) old.grants else emptyList(),
                apps = if (same) old.apps else emptyList(),
            ),
        )
        // The app list is only something to show: its failing fails nothing.
        try { refreshLocked() } catch (_: AccountException) { }
    }

    /**
     * Signs out: the portal forgets the phone and its apps' tokens, and the
     * phone forgets everything but the address. False when the portal could
     * not be told: the phone is signed out all the same, and stays listed on
     * the portal (Account, Devices) until it is removed there or has gone
     * unused long enough.
     */
    fun signOut(): Boolean = lock.withLock {
        val s = _state.value
        var told = true
        if (s.deviceToken.isNotEmpty()) {
            try {
                api.signOut(base(s), s.deviceToken)
            } catch (e: ApiException) {
                told = e.isUnauthorized // already gone there
            } catch (_: IOException) {
                told = false
            } catch (_: AccountException) {
                told = false
            }
        }
        update(State(portalUrl = s.portalUrl))
        told
    }

    /** Asks the portal for the user as they are now and for its apps. */
    fun refresh() = lock.withLock { refreshLocked() }

    private fun refreshLocked() {
        val s = _state.value
        if (!s.signedIn) return
        val info = try {
            api.device(base(s), s.deviceToken)
        } catch (e: ApiException) {
            if (e.isUnauthorized) {
                end()
                return
            }
            throw AccountException(e.message.orEmpty().replaceFirstChar { it.uppercase() })
        } catch (e: IOException) {
            throw AccountException(unreachable(e))
        }
        update(
            _state.value.copy(
                user = info.user.toUser(),
                deviceName = info.device.name.ifBlank { s.deviceName },
                apps = info.apps.map { it.toApp() },
            ),
        )
    }

    /** The portal no longer knows this phone: nothing it gave out is good any more. */
    private fun end() {
        update(_state.value.copy(deviceToken = "", appTokens = emptyMap(), ended = true))
    }

    // ---------------------------------------------------------------- letting apps in

    /**
     * Records that the user lets the Android app [pkg] (signed with [cert],
     * shown as [label]) use their account for the portal's [app], and gets
     * that app's token now, while the user is looking: a failure is theirs
     * to see, not the app's to puzzle over later.
     */
    fun connect(pkg: String, cert: String, label: String, app: String) = lock.withLock {
        val s = _state.value
        if (!s.signedIn) throw AccountException("Sign in to Burrow first")
        if (s.appTokens[app] == null) {
            when (val a = mint(app)) {
                is Answer.Error -> throw AccountException(a.message)
                Answer.SignedOut -> throw AccountException("Burrow has signed this phone out: sign in again")
                else -> {}
            }
        }
        val cur = _state.value
        val grant = Grant(pkg, cert, label, app, now())
        update(cur.copy(grants = cur.grants.filterNot { it.pkg == pkg && it.app == app } + grant))
    }

    /**
     * Takes an app's access back. Its token is revoked on the portal unless
     * another app on the phone is let in to the same portal app (a debug
     * build beside the release one); when the portal cannot be told, the
     * token is at least forgotten here, and the app is given no other.
     */
    fun disconnect(pkg: String, app: String) = lock.withLock {
        val s = _state.value
        val grants = s.grants.filterNot { it.pkg == pkg && it.app == app }
        var tokens = s.appTokens
        if (grants.none { it.app == app } && tokens.containsKey(app)) {
            if (s.signedIn) {
                try { api.revokeAppToken(base(s), s.deviceToken, app) } catch (_: Exception) { }
            }
            tokens = tokens - app
        }
        update(s.copy(grants = grants, appTokens = tokens))
    }

    // ---------------------------------------------------------------- answering apps

    /**
     * What the Android app [pkg], currently signed with [cert] (null when
     * that could not be read), is told when it asks about the portal's [app].
     */
    fun session(pkg: String, cert: String?, app: String): Answer = lock.withLock {
        val s = _state.value
        if (!s.signedIn) return Answer.SignedOut
        if (!granted(s, pkg, cert, app)) return Answer.NotConnected
        s.appTokens[app]?.let { return ok(s, app, it) }
        mint(app)
    }

    /**
     * The server refused [refused]. When that is still the token held, it is
     * dropped and another is asked for, which also settles whether the phone
     * is still signed in at all; when the token has been replaced since,
     * the newer one is the answer.
     */
    fun invalidate(pkg: String, cert: String?, app: String, refused: String): Answer = lock.withLock {
        val s = _state.value
        if (!s.signedIn) return Answer.SignedOut
        if (!granted(s, pkg, cert, app)) return Answer.NotConnected
        val cur = s.appTokens[app]
        if (cur != null && cur != refused) return ok(s, app, cur)
        if (cur != null) update(s.copy(appTokens = s.appTokens - app), notify = false)
        mint(app)
    }

    private fun granted(s: State, pkg: String, cert: String?, app: String): Boolean =
        cert != null && s.grants.any { it.pkg == pkg && it.app == app && it.cert == cert }

    private fun ok(s: State, app: String, token: String): Answer =
        Answer.Ok(s.portalUrl, s.appUrl(app), token, s.user!!)

    /** Asks the portal for [app]'s token and keeps it. Called with the lock held. */
    private fun mint(app: String): Answer {
        val s = _state.value
        val token = try {
            api.mintAppToken(base(s), s.deviceToken, app)
        } catch (e: ApiException) {
            return when (e.code) {
                401 -> {
                    end()
                    Answer.SignedOut
                }
                404 -> Answer.Error("${s.host} has no app called \"$app\"")
                else -> Answer.Error("Burrow refused: ${e.message}")
            }
        } catch (e: IOException) {
            return Answer.Error(unreachable(e))
        } catch (e: AccountException) {
            return Answer.Error(e.message.orEmpty())
        }
        val next = _state.value.copy(appTokens = _state.value.appTokens + (app to token))
        update(next)
        return ok(next, app, token)
    }

    companion object {
        /** The portal's limit on a device's name. */
        const val DEVICE_NAME_MAX = 63

        /**
         * Why the portal was not reached, for the screen. Every one of them
         * says "could not be reached": nothing was refused, and trying again
         * later may work.
         */
        fun unreachable(e: IOException): String = when (e) {
            is NotBurrowException -> "That address answered, but not as a Burrow portal does"
            is UnknownHostException -> "Burrow could not be reached: there is no such address. Is the name right, and is the phone on the home network or the VPN?"
            is SocketTimeoutException, is ConnectException ->
                "Burrow could not be reached: nothing answered at that address. Is the phone on the home network or the VPN?"
            is SSLPeerUnverifiedException, is SSLHandshakeException ->
                "Burrow could not be reached safely: its certificate was not accepted (${e.message}). " +
                    "The app trusts only certificates from a public authority, as a browser does without being told otherwise."
            else -> "Burrow could not be reached (${e.message ?: e.javaClass.simpleName})"
        }
    }
}
