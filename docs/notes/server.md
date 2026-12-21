# Server lifecycle

One detached server owns each instance directory. `bbflow server start`, `stop`, and
`restart` control it. An archive lock and a verified connection make sure that a
command never starts a second server or stops another process. See
[COMMANDS.md](../COMMANDS.md#start-the-server) for the commands. See
[Connections and requests](../PROTOCOL.md#connections-and-requests) for the greeting, its
verification, and the shutdown request, and [Transport](../PROTOCOL.md#transport) for the
protocol version.

## Lifecycle commands

- Lifecycle commands run one at a time within an instance directory.
- The server publishes its connection information atomically in `server.json`, with
  private permissions. The file is disposable.
- When the archive lock is free, a lifecycle command can discard a stale `server.json`.
  It never uses a saved PID or port to stop a process.
- When the lock is held, a lifecycle command requires a verified server connection. It
  fails when the connection information is missing, malformed, or mismatched. A held
  lock without `server.json` occurs only while a server starts.
- When the lock is held and the port refuses connections, the server is shutting down.
  Then `start`, `stop`, and `restart` wait up to 15 seconds for the lock release. They
  do not report an unverified server.
- A failed stop does not start a replacement.

### Shutdown

A server shuts down in this order:

1. It closes the listener and allows one second for HTTP responses to finish.
2. It waits for RPC handlers and agent cleanup. Each view has up to five
   seconds to finish before the server cancels the stream.
3. It closes SQLite.
4. It closes the pipe to its [menu companion](#macos-menu-bar) and waits for it.
5. It removes `server.json`, unless the file belongs to another server instance.
6. It releases the archive lock.

## Loopback address

The server listens only on `127.0.0.1` and `::1`. It holds its port at both addresses,
so no other program can take the requests for `localhost`, which the UI URL uses. A
system without IPv6 loopback uses `127.0.0.1` only. The CLI connects to `127.0.0.1`.
Another device reaches the server only through [remote access](#remote-access).

## Port selection

At start, the server tries the `port` from Settings, then the last port that it used. A
port is usable only when it is free at both addresses. When other programs hold both
ports, the server uses a free port from the operating system. Settings keeps its port,
so the next start tries that port again.

A local program that takes the port while bbflow is stopped gets the requests of open
tabs. The greeting check cannot authenticate that program. A program that gives another
directory, or an incomplete greeting, fails the check, and the tab does not reload.

## Remote access

Remote access lets a browser on another device, such as a phone, use the web UI. A
reverse proxy on the computer of the server forwards the requests to the loopback port.
The supported proxy is [Tailscale Serve](https://tailscale.com/kb/1312/serve). Remote
access is off by default. A remote page has the same UI and operations as a local page.
bbflow does not start, change, or stop Tailscale Serve.

See [REMOTE.md](../REMOTE.md) for the setup, [Remote host](../PROTOCOL.md#remote-host) for the
exact request checks, [Remote access in Settings](settings.md#remote-access-in-settings) for the
page, and [COMMANDS.md](../COMMANDS.md#manage-settings) for the settings keys.

### Remote access settings

Remote access is on only while the switch, `remoteOn`, is on and both values are set.
`remoteHost` is the Host of the remote requests. `remoteLogin` is the Tailscale login
that can use remote access. [Settings](../PROTOCOL.md#settings) gives the accepted values.

- `remoteHost` cannot be an IP address or a name that ends in `localhost`.
- A new database starts with the switch off.
- The switch and each value save alone. Only a save of the switch turns it on. The
  values stay when the switch turns off.
- A change of the switch or of a value is in effect before the reply to its save. It
  cancels other remote RPCs, and it keeps the local ones.
  Thus a remote view that turns the switch off cannot turn it on again.

### Remote requests

A request is local only when its Host is a loopback host name and it has no header of
a reverse proxy, such as `X-Forwarded-Host`. Another request needs the Host
`remoteHost`, the switch on, and exactly one `Tailscale-User-Login` header with the
value `remoteLogin`. See [Host and Origin](../PROTOCOL.md#host-and-origin) for the exact
checks.

Tailscale Serve keeps the Host of the client, but it sets `X-Forwarded-Host` on each
request. Thus a loopback Host through the proxy is never local, also while remote
access is off. Tailscale Serve removes the `Tailscale-User-Login` headers of the client
and sets its own for a user device. A request through Tailscale Funnel has no login,
so the server rejects it.

### Limits

- Remote access admits one host name and one Tailscale login.
- Each device where that Tailscale user is signed in can run commands as the user of
  the server. A lost device needs removal from the tailnet.
- The server has no password and no TLS of its own. Tailscale supplies the encryption
  and the user identity.
- The checks do not authenticate local programs. Such a program can already use the
  loopback host.
- A device with a Tailscale tag has no login, so the server rejects its requests.
- A login with characters outside printable ASCII cannot be saved.
- **Open in browser** needs a local connection. **Show in Finder** acts on the computer of the server.
  `bbflow ui`, the menu bar, and the server start message use the `localhost` URL only.
- The web UI does not work below a path of the proxy.
- Another application at a path of the same HTTPS host and port has the browser origin
  of bbflow, so its scripts can use bbflow. The remote host needs an HTTPS port that
  serves only bbflow.
- Tailscale Serve forwards to a port number. When the server
  [selects another port](#port-selection), the address reaches the program that holds
  the earlier port.
- A reverse proxy that sets no proxy header makes its requests with a loopback Host
  local. A TCP forwarder, such as `tailscale serve --tcp`, sets no header. The settings
  give no protection for a port that it exposes, also while remote access is off.
- The checks with a real Tailscale Serve proxy used one Mac with Tailscale 1.104.7 and
  one iPhone. No check used a real Funnel request, a device with a tag, or another
  reverse proxy, and no check of the switch used a real Tailscale Serve proxy.

## macOS menu bar

On macOS, each new server launches a menu bar companion from the same executable,
without an `.app` bundle. Its menu has **Open UI** and **Quit bbflow**. Other platforms
do not load native menu code. A failed or killed companion does not stop the server or
its sessions.

- Only builds with the link-time variable `main.menuBar=off`, which automated tests use,
  launch no companion.
- The companion verifies its parent before it enters the AppKit event loop. It requires
  a logged-in macOS desktop.
- The server owns an inherited pipe to the companion. At shutdown, it kills a companion
  that does not exit within three seconds, through the original process handle.
- A server crash also closes the pipe and removes the icon. This does not prove that the
  agent processes of the crashed server stopped.
- Open UI uses the verified home-page opener of the CLI.
- Quit keeps the connection information that the companion verified at its start. It
  verifies that identity again on the shutdown connection, without a new read of
  `server.json`. Thus an old menu cannot stop a replacement instance, also one on the
  same port. Quit waits until the lifetime pipe of the server closes.
- For an instance directory that is not the build default, the Quit label shows an
  instance tag in place of the version. The tag adds a hash of the canonical path to
  the folder name, so folders with the same name get different tags.

### Limits

- The server does not launch the companion again. To restore it, restart the server.
- There are no native notifications, login items, settings, or global shortcuts.
