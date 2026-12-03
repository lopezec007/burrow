// The app's own screen: signing in, and once signed in, who that is, the
// apps behind the portal, the apps on this phone that have been let in
// (with the way to take that back), and signing out.
package io.github.lopezec007.burrow.ui

import android.app.Application
import android.content.ActivityNotFoundException
import android.content.Intent
import androidx.core.net.toUri
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import io.github.lopezec007.burrow.BuildConfig
import io.github.lopezec007.burrow.BurrowApp
import io.github.lopezec007.burrow.data.AccountException
import io.github.lopezec007.burrow.data.Grant
import io.github.lopezec007.burrow.data.ServerApp
import io.github.lopezec007.burrow.data.State
import io.github.lopezec007.burrow.ui.theme.BurrowTheme
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.text.DateFormat
import java.util.Date

class MainViewModel(app: Application) : AndroidViewModel(app) {
    private val account = BurrowApp.account(app)
    val state = account.state
    val signIn = SignInModel(account, viewModelScope, allowCleartext = BuildConfig.DEBUG)

    var busy by mutableStateOf(false)
        private set
    /** Why the last refresh failed; null when it worked. What is shown is then what was last known. */
    var stale by mutableStateOf<String?>(null)
        private set
    /** Something to tell the user once, in a dialog. */
    var notice by mutableStateOf<String?>(null)

    fun refresh() {
        if (busy || !state.value.signedIn) return
        busy = true
        viewModelScope.launch {
            stale = try {
                withContext(Dispatchers.IO) { account.refresh() }
                null
            } catch (e: AccountException) {
                e.message
            }
            busy = false
        }
    }

    fun signOut() {
        if (busy) return
        busy = true
        viewModelScope.launch {
            val host = state.value.host
            val told = withContext(Dispatchers.IO) { account.signOut() }
            stale = null
            busy = false
            if (!told) {
                notice = "This phone is signed out, but $host could not be told. It stays listed there under Account, " +
                    "Devices, until you sign it out there too or it has gone unused for 60 days."
            }
        }
    }

    fun disconnect(g: Grant) {
        viewModelScope.launch { withContext(Dispatchers.IO) { account.disconnect(g.pkg, g.app) } }
    }
}

class MainActivity : ComponentActivity() {
    private val vm: MainViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent { BurrowTheme { MainScreen(vm) } }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun MainScreen(vm: MainViewModel) {
    val state by vm.state.collectAsStateWithLifecycle()
    // Each time the app comes to the front: the user's name, the apps and
    // whether the phone is still signed in may all have changed elsewhere.
    LifecycleResumeEffect(state.signedIn) {
        vm.refresh()
        onPauseOrDispose { }
    }
    Scaffold(topBar = { if (state.signedIn) TopAppBar(title = { Text("Burrow") }) }) { inner ->
        Column(
            Modifier
                .fillMaxSize()
                .padding(inner)
                .consumeWindowInsets(inner)
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp, vertical = 16.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            if (state.signedIn) {
                Home(state, vm)
            } else {
                Spacer(Modifier.height(24.dp))
                SignInForm(
                    vm.signIn,
                    heading = "Sign in to Burrow",
                    lead = if (state.ended) {
                        "Burrow signed this phone out (from Account in the browser, by a changed password, or after a long " +
                            "time unused). Sign in again and the apps you had let in carry on."
                    } else {
                        "Sign in once here, and the Burrow apps on this phone use your account."
                    },
                )
            }
        }
    }
    vm.notice?.let { text ->
        AlertDialog(
            onDismissRequest = { vm.notice = null },
            confirmButton = { TextButton(onClick = { vm.notice = null }) { Text("OK") } },
            text = { Text(text) },
        )
    }
}

@Composable
private fun Home(state: State, vm: MainViewModel) {
    val user = state.user ?: return
    var confirmSignOut by remember { mutableStateOf(false) }
    var confirmDisconnect by remember { mutableStateOf<Grant?>(null) }

    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                UserChip(user.id, user.name, user.color, Modifier.testTag("user"))
                if (user.isAdmin) {
                    Spacer(Modifier.width(8.dp))
                    Text("admin", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            Text(state.host, style = MaterialTheme.typography.titleMedium)
            Text("This phone: ${state.deviceName}", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
    if (vm.busy) LinearProgressIndicator(Modifier.fillMaxWidth())
    vm.stale?.let {
        Text("$it. Showing what was last known.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
    }

    Section("On this phone") {
        if (state.grants.isEmpty()) {
            Text(
                "No app on this phone uses your Burrow account yet. An app that works with Burrow offers " +
                    "\"Connect with Burrow\" in its own setup; you are then asked here whether to let it in.",
                style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        state.grants.sortedBy { it.label.lowercase() }.forEachIndexed { i, g ->
            if (i > 0) HorizontalDivider()
            Row(Modifier.fillMaxWidth().padding(vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(g.label, style = MaterialTheme.typography.titleSmall)
                    Text(
                        "uses ${state.title(g.app)} · since ${DateFormat.getDateInstance(DateFormat.MEDIUM).format(Date(g.grantedAt))}",
                        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Text(g.pkg, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                TextButton(onClick = { confirmDisconnect = g }) { Text("Disconnect") }
            }
        }
    }

    Section("Apps on ${state.host}") {
        if (state.apps.isEmpty()) {
            Text("None are installed.", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        val context = LocalContext.current
        state.apps.forEachIndexed { i, app ->
            if (i > 0) HorizontalDivider()
            AppRow(app) {
                // In the browser, where the portal's own login applies: the
                // phone's tokens are for apps, not for a browser.
                try {
                    context.startActivity(Intent(Intent.ACTION_VIEW, state.appUrl(app.name).toUri()))
                } catch (_: ActivityNotFoundException) {
                    vm.notice = "There is no browser to open ${state.appUrl(app.name)} with."
                }
            }
        }
    }

    OutlinedButton(onClick = { confirmSignOut = true }, enabled = !vm.busy, modifier = Modifier.fillMaxWidth().testTag("sign-out")) {
        Text("Sign out")
    }
    Text(
        "Burrow ${BuildConfig.VERSION_NAME}",
        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
    )

    if (confirmSignOut) {
        AlertDialog(
            onDismissRequest = { confirmSignOut = false },
            title = { Text("Sign out of Burrow?") },
            text = {
                Text(
                    if (state.grants.isEmpty()) "This phone is signed out of ${state.host}."
                    else "This phone is signed out of ${state.host}, and the apps on it that use your account stop working until you sign in and let them in again.",
                )
            },
            confirmButton = { TextButton(onClick = { confirmSignOut = false; vm.signOut() }) { Text("Sign out") } },
            dismissButton = { TextButton(onClick = { confirmSignOut = false }) { Text("Cancel") } },
        )
    }
    confirmDisconnect?.let { g ->
        AlertDialog(
            onDismissRequest = { confirmDisconnect = null },
            title = { Text("Disconnect ${g.label}?") },
            text = { Text("${g.label} can no longer use your account for ${state.title(g.app)}. It can ask to be let in again.") },
            confirmButton = { TextButton(onClick = { confirmDisconnect = null; vm.disconnect(g) }) { Text("Disconnect") } },
            dismissButton = { TextButton(onClick = { confirmDisconnect = null }) { Text("Cancel") } },
        )
    }
}

@Composable
private fun Section(title: String, content: @Composable () -> Unit) {
    Column(Modifier.fillMaxWidth()) {
        Text(title, style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.primary)
        Spacer(Modifier.height(4.dp))
        content()
    }
}

@Composable
private fun AppRow(app: ServerApp, onOpen: () -> Unit) {
    Row(Modifier.fillMaxWidth().clickable(onClick = onOpen).padding(vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(app.title, style = MaterialTheme.typography.titleSmall)
            val sub = listOfNotNull(
                app.description.takeIf { it.isNotBlank() },
                if (app.up) app.version.takeIf { it.isNotBlank() } else "not running",
            ).joinToString(" · ")
            if (sub.isNotEmpty()) {
                Text(sub, style = MaterialTheme.typography.bodySmall, color = if (app.up) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.error)
            }
        }
        Text("Open", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
    }
}
