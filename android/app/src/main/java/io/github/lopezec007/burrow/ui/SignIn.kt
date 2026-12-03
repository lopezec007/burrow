// Signing in: Burrow's address, then who (the portal says who can log in)
// and their password. Used by the app's own first screen and by the Connect
// screen, when an app asks to be let in while nobody is signed in.
package io.github.lopezec007.burrow.ui

import android.os.Build
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import io.github.lopezec007.burrow.R
import io.github.lopezec007.burrow.data.Account
import io.github.lopezec007.burrow.data.AccountException
import io.github.lopezec007.burrow.data.LoginUserDto
import io.github.lopezec007.burrow.data.PortalUrl
import io.github.lopezec007.burrow.data.Probe
import io.github.lopezec007.burrow.ui.theme.contrastOn
import io.github.lopezec007.burrow.ui.theme.userColor
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** The sign-in form's state. [scope] runs on the main thread; the portal is asked from Dispatchers.IO. */
class SignInModel(
    private val account: Account,
    private val scope: CoroutineScope,
    /** Whether an address typed with "http://" is taken (debug builds). */
    private val allowCleartext: Boolean,
) {
    // What the phone last knew: the address to offer again, and who was
    // signed in before the session ended. Read when needed, not once: the
    // model outlives a sign-in and the sign-out after it.
    private val before get() = account.state.value

    var address by mutableStateOf(PortalUrl.host(before.portalUrl))
    /** The portal that answered; null while the address is still being asked for. */
    var probe by mutableStateOf<Probe?>(null)
        private set
    var userId by mutableStateOf<Long?>(null)
    var password by mutableStateOf("")
    var deviceName by mutableStateOf(before.deviceName.ifBlank { Build.MODEL.orEmpty().ifBlank { "Phone" } })
    var busy by mutableStateOf(false)
        private set
    var error by mutableStateOf<String?>(null)
        private set

    /** Asks the portal at [address] who can log in, and moves on to them. */
    fun lookUp() {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            try {
                val p = withContext(Dispatchers.IO) { account.probe(address, allowCleartext) }
                probe = p
                val can = p.users.filter { it.hasPassword }
                val was = before
                // Whoever was signed in here before, or the only one there is.
                userId = can.firstOrNull { it.id == was.user?.id && was.portalUrl == p.url }?.id ?: can.singleOrNull()?.id
            } catch (e: AccountException) {
                error = e.message
            } finally {
                busy = false
            }
        }
    }

    fun changeAddress() {
        probe = null
        password = ""
        error = null
    }

    fun signIn() {
        val p = probe ?: return
        val id = userId ?: return
        if (busy || password.isEmpty()) return
        busy = true
        error = null
        scope.launch {
            try {
                withContext(Dispatchers.IO) { account.signIn(p.url, id, password, deviceName) }
                password = ""
                probe = null
            } catch (e: AccountException) {
                error = e.message
            } finally {
                busy = false
            }
        }
    }
}

/** A user's name on their colour, as every Burrow app shows people. */
@Composable
fun UserChip(id: Long, name: String, color: String?, modifier: Modifier = Modifier) {
    val bg = userColor(id, color)
    Text(
        name,
        color = contrastOn(bg),
        style = MaterialTheme.typography.labelLarge,
        modifier = modifier.clip(RoundedCornerShape(50)).background(bg).padding(horizontal = 12.dp, vertical = 4.dp),
    )
}

@Composable
fun SignInForm(model: SignInModel, heading: String, lead: String?, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Image(painterResource(R.drawable.ic_burrow_mark), contentDescription = null, modifier = Modifier.size(40.dp))
            Spacer(Modifier.width(12.dp))
            Text(heading, style = MaterialTheme.typography.headlineSmall)
        }
        if (lead != null) Text(lead, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)

        val probe = model.probe
        if (probe == null) {
            OutlinedTextField(
                value = model.address,
                onValueChange = { model.address = it },
                label = { Text("Burrow's address") },
                placeholder = { Text("burrow.example.com") },
                singleLine = true,
                enabled = !model.busy,
                keyboardOptions = KeyboardOptions(
                    capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false,
                    keyboardType = KeyboardType.Uri, imeAction = ImeAction.Go,
                ),
                keyboardActions = KeyboardActions(onGo = { model.lookUp() }),
                modifier = Modifier.fillMaxWidth().testTag("address"),
            )
            Text(
                "What you type into a browser to open Burrow, with the port if it has one.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            ErrorLine(model.error)
            if (model.busy) LinearProgressIndicator(Modifier.fillMaxWidth())
            Button(onClick = { model.lookUp() }, enabled = !model.busy && model.address.isNotBlank(), modifier = Modifier.fillMaxWidth()) {
                Text("Continue")
            }
        } else {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(PortalUrl.host(probe.url), style = MaterialTheme.typography.titleMedium)
                    if (probe.version.isNotBlank()) {
                        Text("Burrow ${probe.version}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
                TextButton(onClick = { model.changeAddress() }, enabled = !model.busy) { Text("Change") }
            }
            if (probe.users.isEmpty()) {
                Text(
                    "This Burrow has no users yet. Open it in a browser to create the first one, then come back.",
                    style = MaterialTheme.typography.bodyMedium,
                )
                return@Column
            }
            Text("Who are you?", style = MaterialTheme.typography.titleSmall)
            Column(Modifier.selectableGroup()) {
                for (u in probe.users) UserRow(u, selected = model.userId == u.id, enabled = !model.busy) { model.userId = u.id }
            }
            var show by remember { mutableStateOf(false) }
            OutlinedTextField(
                value = model.password,
                onValueChange = { model.password = it },
                label = { Text("Password") },
                singleLine = true,
                enabled = !model.busy && model.userId != null,
                visualTransformation = if (show) VisualTransformation.None else PasswordVisualTransformation(),
                trailingIcon = { TextButton(onClick = { show = !show }) { Text(if (show) "Hide" else "Show") } },
                keyboardOptions = KeyboardOptions(
                    capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false,
                    keyboardType = KeyboardType.Password, imeAction = ImeAction.Go,
                ),
                keyboardActions = KeyboardActions(onGo = { model.signIn() }),
                modifier = Modifier.fillMaxWidth().testTag("password"),
            )
            OutlinedTextField(
                value = model.deviceName,
                onValueChange = { model.deviceName = it.take(Account.DEVICE_NAME_MAX) },
                label = { Text("This phone's name") },
                supportingText = { Text("How Burrow lists this phone under Account, where it can be signed out.") },
                singleLine = true,
                enabled = !model.busy,
                keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Words, imeAction = ImeAction.Done),
                modifier = Modifier.fillMaxWidth().testTag("device-name"),
            )
            ErrorLine(model.error)
            if (model.busy) LinearProgressIndicator(Modifier.fillMaxWidth())
            Button(
                onClick = { model.signIn() },
                enabled = !model.busy && model.userId != null && model.password.isNotEmpty(),
                modifier = Modifier.fillMaxWidth(),
            ) { Text("Sign in") }
        }
    }
}

@Composable
private fun UserRow(u: LoginUserDto, selected: Boolean, enabled: Boolean, onSelect: () -> Unit) {
    // Someone without a password chooses their first one in the browser:
    // that is where its strength is shown and the rules are explained.
    val can = u.hasPassword
    Row(
        Modifier
            .fillMaxWidth()
            .selectable(selected = selected, enabled = enabled && can, role = Role.RadioButton, onClick = onSelect)
            .padding(vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        RadioButton(selected = selected, onClick = null, enabled = enabled && can)
        Spacer(Modifier.width(12.dp))
        UserChip(u.id, u.name, u.color)
        if (!can) {
            Spacer(Modifier.width(12.dp))
            Text(
                "no password yet: choose one in a browser first",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

@Composable
fun ErrorLine(message: String?) {
    if (message.isNullOrBlank()) {
        Spacer(Modifier.height(0.dp))
        return
    }
    Text(
        message,
        color = MaterialTheme.colorScheme.onErrorContainer,
        style = MaterialTheme.typography.bodyMedium,
        fontWeight = FontWeight.Medium,
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(8.dp))
            .background(MaterialTheme.colorScheme.errorContainer)
            .padding(12.dp)
            .testTag("error"),
    )
}
