// What the app remembers: where Burrow is, who is signed in on this phone,
// and which apps the user has let in. Kept encrypted (Vault).
package io.github.lopezec007.burrow.data

import kotlinx.serialization.Serializable

@Serializable
data class User(val id: Long, val name: String, val color: String? = null, val isAdmin: Boolean = false)

/** An app behind the portal, as the portal last listed it. */
@Serializable
data class ServerApp(val name: String, val title: String, val description: String = "", val up: Boolean = true, val version: String = "")

/**
 * The user's word that an app on this phone may use their Burrow account
 * for one app on the portal. The app is known by its package and by the
 * certificate it is signed with ([cert], a SHA-256): another app installed
 * later under the same name is signed by someone else and is not let in.
 */
@Serializable
data class Grant(val pkg: String, val cert: String, val label: String, val app: String, val grantedAt: Long)

@Serializable
data class State(
    /** The portal's address, with its trailing slash; "" before the first sign-in. */
    val portalUrl: String = "",
    /** This phone's own token on the portal; "" when nobody is signed in. */
    val deviceToken: String = "",
    val deviceName: String = "",
    val user: User? = null,
    /**
     * The portal ended the session (signed out under Account, a changed
     * password, 60 days unused). [portalUrl], [user] and [grants] still say
     * whose it was: signing in again as the same user picks up where it stopped.
     */
    val ended: Boolean = false,
    val grants: List<Grant> = emptyList(),
    /** The token of each portal app that has been asked for, by the app's name. */
    val appTokens: Map<String, String> = emptyMap(),
    val apps: List<ServerApp> = emptyList(),
) {
    val signedIn: Boolean get() = deviceToken.isNotEmpty() && user != null

    /** The portal's host (and port when it is not 443), for showing. */
    val host: String get() = PortalUrl.host(portalUrl)

    fun appUrl(app: String): String = "$portalUrl$app/"

    fun title(app: String): String = apps.firstOrNull { it.name == app }?.title ?: app.replaceFirstChar { it.uppercase() }
}
