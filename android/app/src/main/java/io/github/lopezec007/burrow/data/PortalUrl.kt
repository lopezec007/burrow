// The portal's address as a person types it, and as the app keeps it:
// "https://host[:port]/", always with the trailing slash.
package io.github.lopezec007.burrow.data

import java.net.URI
import java.net.URISyntaxException

object PortalUrl {
    sealed interface Parsed {
        data class Ok(val url: String) : Parsed
        data class Bad(val why: String) : Parsed
    }

    /**
     * "burrow.example.com", "burrow.example.com:8443" or a whole address
     * copied from the browser ("https://burrow.example.com:8443/planner/#/list":
     * the portal is the host, so the rest is dropped). Without a scheme it
     * is https. Plain http is only taken when it was typed on purpose and
     * [allowCleartext] (debug builds, for a portal run with -tls off on the
     * developer's machine): a password is not sent in the clear otherwise.
     */
    fun parse(text: String, allowCleartext: Boolean): Parsed {
        var s = text.trim()
        if (s.isEmpty()) return Parsed.Bad("Enter Burrow's address")
        if (!s.contains("://")) s = "https://$s"
        val notOne = Parsed.Bad("This is not an address: ${text.trim()}")
        val uri = try { URI(s) } catch (_: URISyntaxException) { return notOne }
        val scheme = uri.scheme?.lowercase()
        val host = uri.host
        if (host.isNullOrEmpty() || (scheme != "https" && scheme != "http")) return notOne
        if (scheme == "http" && !allowCleartext) {
            return Parsed.Bad("Burrow is reached over https: the password would travel in the clear otherwise")
        }
        if (uri.userInfo != null) return Parsed.Bad("Leave the user name out of the address")
        val port = if (uri.port == -1 || uri.port == defaultPort(scheme)) "" else ":${uri.port}"
        return Parsed.Ok("$scheme://${host.lowercase()}$port/")
    }

    private fun defaultPort(scheme: String) = if (scheme == "http") 80 else 443

    /** "burrow.example.com:8443" for "https://burrow.example.com:8443/"; http is said, https is understood. */
    fun host(stored: String): String = when {
        stored.startsWith("https://") -> stored.removePrefix("https://").trimEnd('/')
        else -> stored.trimEnd('/')
    }
}
