// Who an app on this phone is: its name for the user, and the certificate
// it is signed with, which is what tells it from another app that turns up
// under the same package name.
package io.github.lopezec007.burrow.auth

import android.content.pm.PackageManager
import android.graphics.drawable.Drawable
import java.security.MessageDigest

object Callers {
    /**
     * The SHA-256 of the certificate [pkg] is signed with, in hex (of each,
     * sorted, when it has several signers), or null when the package is not
     * installed or cannot be seen.
     */
    fun cert(pm: PackageManager, pkg: String): String? = try {
        val info = pm.getPackageInfo(pkg, PackageManager.GET_SIGNING_CERTIFICATES).signingInfo
        // apkContentsSigners is who signs it now: the newest key of a
        // rotated signature, or every signer when there are several.
        val sigs = info?.apkContentsSigners
        if (sigs.isNullOrEmpty()) null else sigs.map { digest(it.toByteArray()) }.sorted().joinToString(",")
    } catch (_: PackageManager.NameNotFoundException) {
        null
    }

    fun digest(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) }

    fun label(pm: PackageManager, pkg: String): String = try {
        pm.getApplicationLabel(pm.getApplicationInfo(pkg, 0)).toString()
    } catch (_: PackageManager.NameNotFoundException) {
        pkg
    }

    fun icon(pm: PackageManager, pkg: String): Drawable? = try {
        pm.getApplicationIcon(pkg)
    } catch (_: PackageManager.NameNotFoundException) {
        null
    }
}
