# Spike: macOS approval the daemon can verify (D2)

**Question.** In higher-security mode, can `llmnetd`, running as its own user,
get proof that the person at the Mac authenticated, without trusting anything
the requesting process says?

**Approach.** The requester creates an empty `AuthorizationRef` and sends its
32-byte external form to the verifier. The verifier imports it and calls
`AuthorizationCopyRights` for `org.llmnet.approve` itself. authd draws the
dialog and answers the verifier directly.

## Run it

From a terminal on the Mac's own screen (macOS 14+, Go):

```sh
go build -o macosauthz .
sudo ./setup.sh
./test.sh
sudo ./teardown.sh
```

## Findings without a dialog (macOS 27.2.1, 2026-12-13)

- **Any user can register a new right.** `config.add.` is class `allow`. If
  `org.llmnet.approve` were missing, an agent could define it as `allow`. So
  `llmnet setup --system` must write it as root, and the daemon must check the
  definition before every approval and fail closed. Changing or removing an
  existing right takes root or an admin password.
- **macOS adds `identifier` and `requirement`** to a stored right, recording the
  code signature of the program that wrote it (here `/usr/bin/security`, which
  any user can run). The first version of the definition check refused them.
  `test.sh` step 7 checks that this gives no extra power to modify the right.
- **The built-in `authenticate-session-owner` rule is not usable:** its
  timeout is 2147483647, so one authentication would be reused. The custom
  right in `right.plist` uses `timeout 0` and `shared false`.
- The external form round-trips over a Unix socket (same user). A random
  external form is refused at import.
- With interaction disallowed, the request fails with
  `errAuthorizationInteractionNotAllowed` (-60007).
- The verifier needs cgo, so `llmnetd` on macOS can't be built with
  `CGO_ENABLED=0`, and release builds need a macOS builder.

## Results of `test.sh` (macOS 27.2.1, 2026-12-13)

The verifier ran as a LaunchDaemon under `nobody`.

| Step | Result |
|---|---|
| 1. Approve | **Works.** The daemon's request opened a dialog in the user's session and returned success |
| 2. Cancel | Refused, -60006 |
| 3. Same ref twice | Prompted again; the canceled second request was refused |
| 4. Requester authenticates first (`step4.sh`) | **Prompted again.** The requester obtained the right itself, then handed over the same ref; the daemon still showed its own dialog, and canceling it refused (-60006) |
| 5. Wrong password | Refused; it comes back as canceled (-60006), not denied |
| 6. Squat on a new right | Any user could add it; the definition check refused it |
| 7. Overwrite the right | Refused (-60006); the definition stayed acceptable, so the recorded `requirement` gave no free write |

Touch ID was offered, and the dialog showed the request code.

**Conclusion:** the approach works for D2. The daemon can verify an approval
itself, and an authentication the requester already holds is not reused.

The first run of step 4 proved nothing: with `kAuthorizationFlagPreAuthorize`
the requester got success without any dialog. `-preauthorize` now does a real
acquisition. `test.sh` step 4 uses the same flag.

For the daemon:

- Write the right during `llmnet setup --system`, and check it before each use.
- Import the external form per job and free it with
  `kAuthorizationFlagDestroyRights`.
- A wrong password ends as "canceled", so report both as not approved.

Not covered: headless or SSH sessions (the design falls back to
`sudo llmnet approve`), the 10-minute expiry, and older macOS releases.
