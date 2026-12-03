// What other apps on the phone call (docs/android.md, "The contract"): who
// is signed in to Burrow, where the calling app's server is, and its token.
//
// The provider is exported with no permission, because the apps it serves
// are built and signed apart from Burrow and from each other; what decides
// is the user. An app is told nothing until the user has let it in on the
// Connect screen, and it is recognised from then on by the package the
// system vouches for (callingPackage) together with the certificate it is
// signed with.
package io.github.lopezec007.burrow.auth

import android.content.ContentProvider
import android.content.ContentResolver
import android.content.ContentValues
import android.content.Context
import android.database.Cursor
import android.net.Uri
import android.os.Bundle
import io.github.lopezec007.burrow.BurrowApp
import io.github.lopezec007.burrow.client.BurrowContract
import io.github.lopezec007.burrow.data.Answer

class AuthProvider : ContentProvider() {
    override fun onCreate(): Boolean = true

    override fun call(method: String, arg: String?, extras: Bundle?): Bundle {
        val context = context ?: return error("Burrow is not running")
        val pkg = callingPackage
        // Burrow does not ask itself, and a caller the system cannot name is nobody.
        if (pkg == null || pkg == context.packageName) return bundle(Answer.NotConnected)
        val app = arg.orEmpty()
        if (!BurrowContract.APP_NAME.matches(app)) return error("not an app name: \"$app\"")
        val account = BurrowApp.account(context)
        val cert = Callers.cert(context.packageManager, pkg)
        return when (method) {
            BurrowContract.METHOD_SESSION -> bundle(account.session(pkg, cert, app))
            BurrowContract.METHOD_INVALIDATE -> {
                val refused = extras?.getString(BurrowContract.KEY_TOKEN)
                if (refused.isNullOrEmpty()) error("invalidate needs the token that was refused") else bundle(account.invalidate(pkg, cert, app, refused))
            }
            else -> error("Burrow has no method \"$method\" (contract ${BurrowContract.VERSION})")
        }
    }

    // Nothing is kept in tables: everything is a call().
    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, selectionArgs: Array<out String>?, sortOrder: String?): Cursor? = null
    override fun getType(uri: Uri): String? = null
    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int = 0
    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int = 0

    companion object {
        fun authority(context: Context): String = context.packageName + BurrowContract.AUTHORITY_SUFFIX

        /** What clients watch for changes (BurrowAuth.observe). */
        fun sessionUri(context: Context): Uri = Uri.Builder()
            .scheme(ContentResolver.SCHEME_CONTENT).authority(authority(context)).appendPath(BurrowContract.PATH_SESSION).build()

        private fun base(status: String) = Bundle().apply {
            putInt(BurrowContract.KEY_CONTRACT, BurrowContract.VERSION)
            putString(BurrowContract.KEY_STATUS, status)
        }

        fun error(message: String): Bundle = base(BurrowContract.STATUS_ERROR).apply { putString(BurrowContract.KEY_ERROR, message) }

        fun bundle(a: Answer): Bundle = when (a) {
            is Answer.Ok -> base(BurrowContract.STATUS_OK).apply {
                putString(BurrowContract.KEY_PORTAL_URL, a.portalUrl)
                putString(BurrowContract.KEY_APP_URL, a.appUrl)
                putString(BurrowContract.KEY_TOKEN, a.token)
                putLong(BurrowContract.KEY_USER_ID, a.user.id)
                putString(BurrowContract.KEY_USER_NAME, a.user.name)
                a.user.color?.let { putString(BurrowContract.KEY_USER_COLOR, it) }
                putBoolean(BurrowContract.KEY_USER_IS_ADMIN, a.user.isAdmin)
            }
            Answer.SignedOut -> base(BurrowContract.STATUS_SIGNED_OUT)
            Answer.NotConnected -> base(BurrowContract.STATUS_NOT_CONNECTED)
            is Answer.Error -> error(a.message)
        }
    }
}
