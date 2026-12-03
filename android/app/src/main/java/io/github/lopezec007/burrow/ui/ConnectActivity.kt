// Where another app sends the user to be let in (BurrowContract.ACTION_CONNECT).
//
// The app starts this for a result; the system then says which package did
// (callingPackage), and that, with the certificate the package is signed
// with, is who is let in. Nothing is given on the app's say-so: the screen
// names the app and what it asks for, and only the user's "Allow" records
// it. When nobody is signed in, signing in comes first, on the same screen.
package io.github.lopezec007.burrow.ui

import android.app.Activity
import android.app.Application
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.core.graphics.drawable.toBitmap
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import io.github.lopezec007.burrow.BuildConfig
import io.github.lopezec007.burrow.BurrowApp
import io.github.lopezec007.burrow.auth.Callers
import io.github.lopezec007.burrow.client.BurrowContract
import io.github.lopezec007.burrow.data.AccountException
import io.github.lopezec007.burrow.ui.theme.BurrowTheme
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** Who asks, and for what. */
data class Request(val pkg: String, val cert: String, val label: String, val app: String)

class ConnectViewModel(app: Application) : AndroidViewModel(app) {
    private val account = BurrowApp.account(app)
    val state = account.state
    val signIn = SignInModel(account, viewModelScope, allowCleartext = BuildConfig.DEBUG)

    var busy by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)
        private set
    var done by mutableStateOf(false)
        private set

    /** Whether the user has let this very app (same package, same signature) in before. */
    fun alreadyLetIn(r: Request): Boolean = state.value.grants.any { it.pkg == r.pkg && it.app == r.app && it.cert == r.cert }

    fun allow(r: Request) {
        if (busy || done) return
        busy = true
        error = null
        viewModelScope.launch {
            try {
                withContext(Dispatchers.IO) { account.connect(r.pkg, r.cert, r.label, r.app) }
                done = true
            } catch (e: AccountException) {
                error = e.message
            } finally {
                busy = false
            }
        }
    }
}

class ConnectActivity : ComponentActivity() {
    private val vm: ConnectViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setResult(Activity.RESULT_CANCELED)
        // "Allow" is not to be pressed through something drawn over it.
        window.decorView.filterTouchesWhenObscured = true

        val request = request()
        setContent {
            BurrowTheme {
                ConnectScreen(
                    vm, request,
                    onCancel = { finish() },
                    onDone = {
                        setResult(Activity.RESULT_OK)
                        finish()
                    },
                )
            }
        }
    }

    /** Null when it cannot be told who asks or for what: then nothing can be allowed. */
    private fun request(): Request? {
        // Only set when the app started this for a result, and then by the
        // system: an app cannot pass itself off as another.
        val pkg = callingPackage ?: return null
        if (pkg == packageName) return null
        val app = intent.getStringExtra(BurrowContract.EXTRA_APP) ?: return null
        if (!BurrowContract.APP_NAME.matches(app)) return null
        val cert = Callers.cert(packageManager, pkg) ?: return null
        return Request(pkg, cert, Callers.label(packageManager, pkg), app)
    }
}

@Composable
private fun ConnectScreen(vm: ConnectViewModel, request: Request?, onCancel: () -> Unit, onDone: () -> Unit) {
    val state by vm.state.collectAsStateWithLifecycle()
    LaunchedEffect(vm.done) { if (vm.done) onDone() }
    // Signed in again after the session had ended, with the app let in
    // before: the user's earlier word still stands, and is not asked for twice.
    LaunchedEffect(state.signedIn, request) {
        if (state.signedIn && request != null && vm.alreadyLetIn(request)) vm.allow(request)
    }
    Scaffold { inner ->
        Column(
            Modifier
                .fillMaxSize()
                .padding(inner)
                .consumeWindowInsets(inner)
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp, vertical = 24.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            when {
                request == null -> {
                    Text("Burrow", style = MaterialTheme.typography.headlineSmall)
                    Text(
                        "This screen lets another app use your Burrow account, but Burrow could not tell which app asked. " +
                            "Go back to the app and choose \"Connect with Burrow\" there.",
                        style = MaterialTheme.typography.bodyMedium,
                    )
                    OutlinedButton(onClick = onCancel, modifier = Modifier.fillMaxWidth()) { Text("Close") }
                }
                !state.signedIn -> {
                    SignInForm(
                        vm.signIn,
                        heading = "Sign in to Burrow",
                        lead = "${request.label} wants to use your Burrow account. Sign in first; you are then asked whether to let it in.",
                    )
                    OutlinedButton(onClick = onCancel, modifier = Modifier.fillMaxWidth()) { Text("Cancel") }
                }
                else -> Consent(vm, request, state.title(request.app), state.host, onCancel)
            }
        }
    }
}

@Composable
private fun Consent(vm: ConnectViewModel, r: Request, appTitle: String, host: String, onCancel: () -> Unit) {
    val state by vm.state.collectAsStateWithLifecycle()
    val user = state.user ?: return
    val context = LocalContext.current
    val icon = remember(r.pkg) { Callers.icon(context.packageManager, r.pkg)?.toBitmap(96, 96)?.asImageBitmap() }

    Text("Let ${r.label} in?", style = MaterialTheme.typography.headlineSmall)
    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (icon != null) {
                    Image(icon, contentDescription = null, modifier = Modifier.size(48.dp))
                    Spacer(Modifier.width(12.dp))
                }
                Column {
                    Text(r.label, style = MaterialTheme.typography.titleMedium, modifier = Modifier.testTag("caller"))
                    Text(r.pkg, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            Text("wants to use", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text("$appTitle on $host", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("as", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Spacer(Modifier.width(8.dp))
                UserChip(user.id, user.name, user.color)
            }
        }
    }
    Text(
        "It will be able to do in $appTitle whatever you can do there, and nothing in Burrow's other apps. " +
            "You can take this back in Burrow at any time.",
        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
    ErrorLine(vm.error)
    if (vm.busy) LinearProgressIndicator(Modifier.fillMaxWidth())
    Spacer(Modifier.height(4.dp))
    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        OutlinedButton(onClick = onCancel, enabled = !vm.busy, modifier = Modifier.weight(1f)) { Text("Cancel") }
        Button(onClick = { vm.allow(r) }, enabled = !vm.busy, modifier = Modifier.weight(1f).testTag("allow")) { Text("Allow") }
    }
}
