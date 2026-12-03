// The portal's API as the phone uses it (docs/design.md, section 3): who can
// log in, signing this phone in, and what a signed-in phone may ask for.
// Network failures are IOException, the portal's refusals ApiException.
//
// The requests are made with the platform's own HttpURLConnection: five
// small JSON calls do not need a library, and what is not in the app cannot
// bring anything along (the build keeps Google Play Services out; this
// keeps even a mention of them out).
package io.github.lopezec007.burrow.data

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder

/** Something answered, but it is not a Burrow portal (a router's page, another server on that port). */
class NotBurrowException : IOException("it answered, but not as a Burrow portal does")

/** The portal's refusal: the HTTP status and its own "error" message. */
class ApiException(val code: Int, message: String) : Exception(message) {
    /** The token names no live device: the session is over. */
    val isUnauthorized get() = code == 401
}

@Serializable
data class LoginUserDto(val id: Long, val name: String, val color: String? = null, @SerialName("has_password") val hasPassword: Boolean = true)

@Serializable
data class VersionDto(val version: String = "", val date: String = "", val build: String = "")

@Serializable
data class SessionInfoDto(val users: List<LoginUserDto> = emptyList(), @SerialName("first_user") val firstUser: Boolean = false, val burrow: VersionDto? = null)

@Serializable
data class UserDto(val id: Long, val name: String, val color: String? = null, @SerialName("is_admin") val isAdmin: Boolean = false) {
    fun toUser() = User(id, name, color, isAdmin)
}

@Serializable
data class DeviceDto(val id: Long = 0, val name: String = "")

@Serializable
data class AppDto(val name: String, val title: String = "", val description: String = "", val up: Boolean = true, val version: String = "") {
    fun toApp() = ServerApp(name, title.ifBlank { name }, description, up, version)
}

@Serializable
data class SignedInDto(val token: String, val device: DeviceDto = DeviceDto(), val user: UserDto)

@Serializable
data class DeviceInfoDto(val device: DeviceDto = DeviceDto(), val user: UserDto, val apps: List<AppDto> = emptyList(), val burrow: VersionDto? = null)

@Serializable
private data class AppTokenDto(val app: String = "", val token: String)

@Serializable
private data class ErrorDto(val error: String = "")

class PortalApi(
    // Short timeouts: a provider call from another app waits on these.
    private val connectTimeoutMs: Int = 6_000,
    private val readTimeoutMs: Int = 12_000,
) {
    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true }

    /** [base] is the portal's address as kept ("https://host/"); the segments are not yet encoded. */
    private fun url(base: String, vararg segments: String): URL =
        URL(base + "api/" + segments.joinToString("/") { URLEncoder.encode(it, "UTF-8").replace("+", "%20") })

    /** The answer's body, or ApiException for anything but a 2xx. */
    private fun exec(method: String, url: URL, token: String? = null, body: String? = null): String {
        val c = url.openConnection() as HttpURLConnection
        try {
            c.requestMethod = method
            c.connectTimeout = connectTimeoutMs
            c.readTimeout = readTimeoutMs
            // The portal redirects nothing the phone asks for; a redirect is
            // something else answering, and a token does not follow it there.
            c.instanceFollowRedirects = false
            c.useCaches = false
            c.setRequestProperty("Accept", "application/json")
            if (token != null) c.setRequestProperty("Authorization", "Bearer $token")
            if (body != null) {
                c.doOutput = true
                c.setRequestProperty("Content-Type", "application/json; charset=utf-8")
                c.outputStream.use { it.write(body.encodeToByteArray()) }
            }
            val code = c.responseCode
            val text = try {
                (if (code < 400) c.inputStream else c.errorStream)?.use { it.readBytes().decodeToString() }.orEmpty()
            } catch (_: IOException) {
                ""
            }
            if (code !in 200..299) {
                val msg = try { json.decodeFromString(ErrorDto.serializer(), text).error } catch (_: Exception) { "" }
                throw ApiException(code, msg.ifBlank { "HTTP $code" })
            }
            return text
        } finally {
            c.disconnect()
        }
    }

    private fun <T> decode(serializer: kotlinx.serialization.KSerializer<T>, body: String): T = try {
        json.decodeFromString(serializer, body)
    } catch (e: Exception) {
        throw NotBurrowException()
    }

    /** GET /api/session: who can log in here. Also how a Burrow portal is told from anything else. */
    fun sessionInfo(base: String): SessionInfoDto {
        val info = decode(SessionInfoDto.serializer(), exec("GET", url(base, "session")))
        if (info.burrow == null) throw NotBurrowException()
        return info
    }

    /** POST /api/auth/device: signs this phone in as the user; the token is the phone's own from then on. */
    fun signIn(base: String, userId: Long, password: String, deviceName: String): SignedInDto {
        val body = buildJsonObject { put("user_id", userId); put("password", password); put("name", deviceName) }.toString()
        return decode(SignedInDto.serializer(), exec("POST", url(base, "auth", "device"), body = body))
    }

    /** GET /api/device: the phone's session, its user as they are now, and the apps behind the portal. */
    fun device(base: String, token: String): DeviceInfoDto =
        decode(DeviceInfoDto.serializer(), exec("GET", url(base, "device"), token))

    /** POST /api/device/tokens: a new token for one app, replacing the phone's earlier one for it. */
    fun mintAppToken(base: String, token: String, app: String): String {
        val body = buildJsonObject { put("app", app) }.toString()
        return decode(AppTokenDto.serializer(), exec("POST", url(base, "device", "tokens"), token, body)).token
    }

    /** DELETE /api/device/tokens/{app} */
    fun revokeAppToken(base: String, token: String, app: String) {
        exec("DELETE", url(base, "device", "tokens", app), token)
    }

    /** DELETE /api/device: signs the phone out; its apps' tokens go with it. */
    fun signOut(base: String, token: String) {
        exec("DELETE", url(base, "device"), token)
    }
}
