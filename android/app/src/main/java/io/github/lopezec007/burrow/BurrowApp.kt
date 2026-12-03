// Application: owns the one Account of the process (no DI framework), and
// tells the apps that watch Burrow when it changes.
package io.github.lopezec007.burrow

import android.app.Application
import android.content.Context
import io.github.lopezec007.burrow.auth.AuthProvider
import io.github.lopezec007.burrow.data.Account
import io.github.lopezec007.burrow.data.KeystoreBox
import io.github.lopezec007.burrow.data.PortalApi
import io.github.lopezec007.burrow.data.Vault
import java.io.File

class BurrowApp : Application() {
    /**
     * Made when first asked for: the provider may be called before anything
     * else of the app has run, and then this is what starts it.
     */
    val account: Account by lazy {
        Account(Vault(File(filesDir, "account"), KeystoreBox()), PortalApi()).also { a ->
            a.onChange = { contentResolver.notifyChange(AuthProvider.sessionUri(this), null) }
        }
    }

    companion object {
        fun account(context: Context): Account = (context.applicationContext as BurrowApp).account
    }
}
