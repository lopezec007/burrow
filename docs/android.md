# Burrow for Android: design and the app contract

The suite's apps have Android apps of their own (Planner's, Tracker's,
Magpie's). Burrow for Android is where the phone signs in, once, and it
gives each of them what it needs to reach its server as that user. This
file is the contract between the Burrow app, the portal and an app that
uses it; `android/README.md` says how to build and install it.

```
 on the phone                                          on the server
┌──────────────────────────┐   POST /api/auth/device  ┌───────────────────────┐
│ Burrow (the app)         │──────────────────────────► burrow (portal)        │
│  the phone's own token   │   POST /api/device/tokens│  Devices               │
│  the apps let in         │──────────────────────────►  Device_App_Tokens     │
└───────▲──────────────────┘                          │                       │
        │ session() / invalidate()   (a provider)     │  /planner/...  ───────┼──► planner
        │ CONNECT                    (an activity)    │   Bearer ba_...       │    X-Burrow-Auth: session
┌───────┴──────────────────┐                          │                       │    X-Burrow-User: 3
│ Planner (its Android app)│──────────────────────────►                       │
└──────────────────────────┘  Authorization: Bearer   └───────────────────────┘
```

Decided, not open: no Google Play Services, nor anything that needs them
(the phones run GrapheneOS); one account on a phone (one portal, one user);
HTTPS only; the user, not a signature or a permission, decides which apps
are let in; an app gets a token for its own app on the portal and for
nothing else; the apps are separate builds that share one source file, not
a library release.

## 1. Names

| Thing | Value |
|---|---|
| Project | `android/` in the Burrow repository: `:app` (Burrow), `:client` (the one file an app needs), `:sample` (the smallest app that uses it) |
| Package | `io.github.lopezec007.burrow`; the debug build is `io.github.lopezec007.burrow.debug` and installs beside it (an app uses the release build when both are there) |
| Provider authority | the installed package's name + `.auth` |
| Connect action | `io.github.lopezec007.burrow.action.CONNECT` (the same in both builds) |
| Contract version | 1 (`BurrowContract.VERSION`) |
| Android | minSdk 36, targetSdk 36, as Planner's and Tracker's apps |

## 2. What the portal does for it (Burrow 0.6.0)

`docs/design.md` has the tables and the routes; in outline:

- `POST /api/auth/device {user_id, password, name}` signs the phone in and
  answers with the **device token** (`bd_...`). It is the phone's session:
  good for the `/api/device` routes and nothing else, kept until the phone
  signs out, is signed out under Account in the portal, has gone unused for
  60 days, or its user's password is changed or reset.
- `POST /api/device/tokens {app}` mints the device's **app token**
  (`ba_...`) for one app. Sent as `Authorization: Bearer` to any path under
  `/<app>/`, it makes the request that user's: the app behind the portal is
  told `X-Burrow-Auth: session` and `X-Burrow-User`, exactly as for a
  logged-in browser. It opens no other app and nothing of the portal's own
  API. It dies with its device.

So the portal's users are the phone's users: there is no token for an admin
to make and paste, an app's requests are a person's (the app's `GET
/api/me` answers), and taking a phone's access away is one button under
Account.

## 3. What the Burrow app keeps

One file in its private storage, encrypted with AES-256-GCM under a key
that is made in the Android keystore and cannot leave it: the portal's
address, the device token, the user (id, name, colour, admin), the portal's
app list as last seen, each app token it has minted, and the grants (below).
The app is excluded from backups and device transfers; a file that cannot be
decrypted (another phone's keystore) is an empty account.

The key asks for no unlock: the apps Burrow serves sync in the background.

## 4. Letting an app in

An app is told nothing until the user has let it in, and what the user
allows is one Android app, for one app on the portal:

```
Grant: the Android package, the SHA-256 of the certificate it is signed with,
       its label (as it was when allowed), the portal app's name, when
```

1. The app starts the Connect activity **for a result**, with the extra
   `app` = its name on the portal (`planner`). Started that way, the system
   tells Burrow which package is asking; nothing the app says about itself
   is believed. Started any other way, the screen says it cannot tell who
   asked and offers nothing to allow.
2. When nobody is signed in, the same screen signs in first (address, who,
   password, the phone's name).
3. The screen names the app (label, icon, package), the portal app it wants
   and the user it would act as. "Allow" asks the portal for the app token
   then and there, so that a failure is the user's to see, records the
   grant, and returns `RESULT_OK`. "Cancel" returns `RESULT_CANCELED`.
4. An app that had been let in before the session ended (same package, same
   certificate) is not asked about twice: after signing in, the screen
   returns `RESULT_OK` by itself.

A grant holds for the package **and** its signing certificate. An app that
turns up later under the same package name, signed by someone else, is not
the app that was let in, and is told `not_connected`. Nothing is granted by
signature alone, and the provider has no permission on it: the suite's apps
are built and signed apart (and mostly as debug builds), so there is no key
to trust, and one tap per app is the whole cost of not needing one.

Grants belong to the account. Signing out forgets them. A session that the
portal ended keeps them, for the same user signing in again on the same
portal; anyone else starts with none.

## 5. The contract (version 1)

Everything is a `call()` on the provider `content://<package>.auth/session`;
`BurrowAuth` in `android/client` wraps it, and is the only code an app
needs. The calls block (they may make Burrow talk to the portal, for
seconds at worst): not on the main thread. They work with the Burrow app's
process dead (a provider call starts it), so background work needs nothing
else.

| Call | `arg` | `extras` | |
|---|---|---|---|
| `session` | the app's name on the portal | | What holds now. |
| `invalidate` | the app's name | `token`: the token the server refused | The server answered 401. A token that is still the one held is dropped and another minted (which also settles whether the phone is signed in at all); one that has been replaced since is answered with the newer. Call it once for a refusal, not in a loop. |

The answer is a `Bundle`:

| Key | |
|---|---|
| `contract` | int, 1 |
| `status` | `ok`, `signed_out` (nobody is signed in, or the portal ended the session), `not_connected` (the user has not let this app in, or took that back), `error` (it could not be found out just now: `error` says why, and nothing has changed) |
| `portal_url` | `https://burrow.example.com/` |
| `app_url` | `https://burrow.example.com/planner/`: the app's server, with the trailing slash |
| `token` | the app token: `Authorization: Bearer <token>` on every request under `app_url` |
| `user_id`, `user_name`, `user_color`, `user_is_admin` | long, string, string (absent when the user has none), boolean: the user the requests are made as |

(The last five only with `ok`.) An unknown method, or an `arg` that is not
an app name, is `error`.

`content://<package>.auth/session` is notified whenever an answer may have
changed: a sign-in, a sign-out, another user, a new token, a grant taken
back. An app that shows who is signed in registers an observer
(`BurrowAuth.observe`); one that only syncs can ask again when it next runs.

What an app does:

- At setup, `session()`: `ok` is everything it needs; `not_connected` and
  `signed_out` lead to the Connect activity; when the Burrow app is not
  installed, it says so (and may keep a way to enter an address by hand).
- It sends the token as `Authorization: Bearer` to `app_url` and nowhere
  else, keeps it as it keeps any credential, and asks `session()` again when
  it starts and when notified, since the token and the user can change.
- On a 401 from the server it calls `invalidate(token)` once and goes by the
  answer: `ok` is a new token to retry with; `signed_out` and
  `not_connected` are for the user to mend in Burrow, and are said so.
  502 to 504 mean the app's server is down behind the portal: nothing about
  the token.
- Its manifest declares what lets it see the Burrow app at all:

  ```xml
  <queries>
      <package android:name="io.github.lopezec007.burrow" />
      <package android:name="io.github.lopezec007.burrow.debug" />
  </queries>
  ```

What an app's server does: nothing new. Behind the portal, a phone's
request is a session of the user (`docs/design.md`, section 4). Its paths
need not be in `TOKEN_PATHS`. An app whose phones reach it on a port of its
own, around the portal, is not covered: Burrow can only vouch for what
comes through it.

## 6. No Google Play Services

Nothing in the app uses them or anything built on them: no push (there is
none; apps ask when they run), no Google sign-in, no SafetyNet or Play
Integrity, no Play Core, no ML Kit, no ads or analytics. It is kept that way
by the build, not by care:

- `checkNoPlayServices` (every module, before every build) reads the
  resolved dependencies and fails on any artifact from Play Services,
  Firebase, Play Core and their kin, however far down the tree.
- `checkReleaseApk` (after every `assembleRelease`) reads the code that is
  actually shipped and fails if it so much as mentions them.

What is in: androidx (AOSP's own libraries: Compose, activity, lifecycle,
core), Kotlin's standard library, coroutines and serialization. HTTP is the
platform's `HttpURLConnection`; storage is the platform's keystore and a
file. The only permission is `INTERNET`.

(A debug build is not shrunk, and carries two string constants that
androidx.activity keeps for its photo picker, which Burrow never opens;
they name a Play Services intent and do nothing without it. The release
build has neither.)

## 7. Network policy

The app talks to one host, the portal the user signed in to, over HTTPS
with a certificate from an authority the system trusts; certificates the
user installed are not trusted, and there is no way to accept a self-signed
one. An address typed without a scheme is `https`. Plain `http` exists only
in the debug build, and only for an address typed with `http://` in front:
for a development portal run with `-tls off`.

The portal's own redirects are not followed with a token: something that
redirects is not the portal.

## 8. Not done

- Nothing is left to move: every Android app of the suite signs in here.
  Planner's does since its 1.3.0; Magpie's since its 0.3.0, with Magpie
  0.7.0 (Magpie's web UI passes the phone's requests on to the engine's
  API, which had been on a port of its own); Tracker's since its 0.2.0,
  with Tracker 0.3.0 (the API behind the portal already had the phones'
  routes; Tracker's own port without a login stays open until
  `TRACKER_ADDR=off` closes it, and its app can still be pointed at it by
  hand).
- A user without a password cannot choose their first one on the phone; the
  browser's login page does that.
- One account at a time.
