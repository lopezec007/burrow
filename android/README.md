# Burrow for Android

Where the phone signs in to Burrow, once, for every app of the suite that
has an Android app. You sign in here (the portal's address, who you are,
your password); Planner's app, and the others as they take it up, then ask
Burrow for their server and their token instead of each having an address
and an API token typed into it. What an app may use is yours to allow, app
by app, and to take back.

Kotlin and Jetpack Compose, for GrapheneOS: **no Google Play Services**, and
nothing that needs them. The design, and what an app does to use Burrow, is
in [../docs/android.md](../docs/android.md).

It needs Burrow 0.6.0 or later on the server.

## Using it

1. Install it (below) and open it. Enter Burrow's address as you type it in
   a browser (`burrow.example.com`, or `burrow.example.com:8443`), choose
   yourself, enter your password, and give the phone a name.
2. Open an app that works with Burrow and choose **Connect with Burrow** in
   its setup. Burrow asks whether to let it in; allow it. That is all the
   setup the app needs.
3. Burrow's own screen shows who is signed in, the apps on this phone that
   you have let in (**Disconnect** takes one back) and the apps on the
   server (tapping one opens it in the browser).

**Sign out** signs the phone out of Burrow and with it every app on it. The
same can be done from anywhere: in the portal, **Account** lists the phones
you are signed in on, each with a **Sign out** button. Changing your
password signs every phone out too. After any of these the apps say that
Burrow is signed out; sign in again here and they carry on, without being
set up again.

A user who has no password yet chooses the first one in a browser.

## Network policy

The app connects to one host, the Burrow you signed in to, over HTTPS, and
to nothing else: no analytics, no crash reporting, no update check. The
portal's certificate must be one the system trusts (Let's Encrypt, as
`deploy/setup-cert.sh` sets up); the self-signed certificate of a new
installation is not accepted, and there is no way to wave it through. The
only permission is `INTERNET`. GrapheneOS's Network toggle must stay on for
the app, and the phone must be able to reach the server (home network or
VPN) when you sign in and whenever an app first connects; after that the
apps hold their own tokens, and Burrow is only asked when one is refused.

What the app keeps (the address, your user, the tokens, the apps you let
in) is one file, encrypted with a key in the phone's keystore, and left out
of backups.

## Build

Needs a JDK (17 or later) and the Android SDK with platform 36; Planner's
`android/SETUP.md` describes that setup, and this project uses the same
versions. From the top of the repository:

```bash
make android            # debug APK: android/app/build/outputs/apk/debug/app-debug.apk
make android-test       # unit tests
make android-release    # signed release APK in dist/ (needs android/keystore.properties)
make android-install    # the debug build onto the phone on adb
```

(`ANDROID_HOME` defaults to `/opt/android-sdk`.) The debug build is the
package `io.github.lopezec007.burrow.debug` and installs beside a release
build; apps find either. It differs from the release build in one thing
that matters: it will talk plain `http` to an address typed with `http://`
in front, for a development portal (`burrow -tls off`). The release build
will not.

Release signing: copy `keystore.properties.example` to
`keystore.properties` and follow it. Without it the release APK is built
unsigned.

### No Google Play Services, checked

Two checks keep it so, and fail the build otherwise:

```bash
cd android
./gradlew checkNoPlayServices     # every module's dependencies, however deep (runs before every build)
./gradlew :app:assembleRelease    # ends with :app:checkReleaseApk: the shipped code does not mention them
```

Adding a dependency that pulls in Play Services, Firebase, Play Core or the
like stops the build with the artifact's name.

### Trying it without a phone

```bash
# a portal without TLS on this machine, with made-up users (Alex, password "alex")
go run ./cmd/devtool reset "$DSN" && go run ./cmd/devtool demo "$DSN"     # a database whose name ends in _dev
./burrow -addr 127.0.0.1:8480 -tls off -http-addr off -db "$DSN" -backup-dir off \
    -apps-dir dev/apps.d -conf dev/burrow.conf -update-dir dev/update

# on an emulator (the "default" system image has no Google services, like GrapheneOS)
adb install android/app/build/outputs/apk/debug/app-debug.apk
adb install android/sample/build/outputs/apk/debug/sample-debug.apk
```

In the app, the address is `http://10.0.2.2:8480` (the emulator's name for
this machine). `sample` is the smallest app that uses Burrow: **Connect
with Burrow**, **Ask Burrow**, **Call the server** (`GET <app>/api/me` with
its token) and **Token refused**, with the app's name on the portal typed
at the top.

## Using Burrow from an app

An app needs one file, `client/src/main/java/io/github/lopezec007/burrow/client/BurrowAuth.kt`,
which uses nothing but the platform: keep a copy of it in the app (same
package), as Planner does, or include the `:client` module. Then:

```xml
<!-- AndroidManifest.xml: without this the Burrow app cannot be seen -->
<queries>
    <package android:name="io.github.lopezec007.burrow" />
    <package android:name="io.github.lopezec007.burrow.debug" />
</queries>
```

```kotlin
val burrow = BurrowAuth(context, "planner")          // the app's name on the portal

when (val s = burrow.session()) {                    // blocks: not on the main thread
    is BurrowSession.Ok -> {
        // s.appUrl   "https://burrow.example.com/planner/"
        // s.token    "Authorization: Bearer <token>" on every request under appUrl
        // s.user     id, name, color, isAdmin: who the server takes the requests to be from
    }
    BurrowSession.NotConnected,
    BurrowSession.SignedOut -> startActivityForResult(burrow.connectIntent(), REQUEST_CONNECT)
    BurrowSession.NotInstalled -> { /* say that the Burrow app is needed */ }
    is BurrowSession.Error -> { /* s.message; nothing changed, try again later */ }
}

// The server answered 401: tell Burrow once, and go by its answer.
val next = burrow.invalidate(token)                  // Ok with a new token, or SignedOut / NotConnected

// Told when the account changes (optional).
val watching = burrow.observe(handler) { /* ask session() again */ }
```

The server side needs nothing: behind the portal, the phone's requests
arrive as the user's (`docs/design.md`, section 4).
