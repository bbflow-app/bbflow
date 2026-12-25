# HTML artifacts

A session can [save](../COMMANDS.md#create-an-artifact) a self-contained static
site. SQLite stores the latest copy under a random ID. A single HTML file becomes
`index.html`. An update checks the session ID and replaces all files in one
transaction. Removing the worktree keeps the site. Even an old reply opens the
current site. A fork does not copy the artifact.

Upload only the build output. Use relative URLs for assets, ES modules, fetch
and page links. A leading slash points outside the site. Use explicit file
names for page links. The server does not redirect paths or run backend code.

The [viewer](../PROTOCOL.md#artifact-viewer) fills the tab. A standalone web app
includes a link back to bbflow. Anyone with access to the instance can open
the viewer. The viewer embeds the entry page in a frame with an opaque origin.
Its frame policy limits navigation to this preview. Every file response also
sets a sandbox and restricts resource loads to the preview. The file URLs
carry a temporary read token. Share only the viewer URL.

Keep secrets out of the site. Scripts can still send WebRTC ICE traffic to
STUN and TURN servers. The sandbox blocks popups, parent navigation and form
submission. Chrome also suppresses the `submit` event. WebKit can still fire it.
Access to `localStorage` or `sessionStorage` throws a security error.
