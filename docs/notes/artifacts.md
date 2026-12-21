# HTML artifacts

A session can [create](../COMMANDS.md#create-an-artifact) a private HTML page.
SQLite stores the latest copy under a random ID. An update checks the session
ID and replaces the page in one statement. Removing a worktree leaves the page
available. An artifact link always opens the current page, even in an old reply.
The transcript retains the original link. A fork does not copy the artifact.

Use one nonempty UTF-8 HTML file up to 4 MiB without null bytes. Inline styles
and scripts can run. Embed images, fonts, and media with data URLs.
The [viewer](../PROTOCOL.md#artifact-viewer) fills the browser tab and does not
serve other files. In a standalone web app, the viewer includes a link to
the bbflow home page. A page that depends on other files or a network
service can appear incomplete.

The viewer uses the same local and remote access rules as the web UI.
The ID is a locator. Anyone with access to the instance can read its artifacts.
The server escapes the HTML into a sandboxed frame. Both the viewer and the
frame have opaque origins. The viewer's content security policy blocks HTTP
requests, WebSockets, external resources and frame navigation to other sites.
Scripts can still send WebRTC ICE traffic to STUN and TURN servers. Keep
secrets out of artifacts. The frame cannot open windows or navigate the parent.
The web UI keeps its own content security policy.

The sandbox blocks form submission. In tests, Chrome suppressed the `submit`
event while WebKit still fired it. Access to `localStorage` or `sessionStorage`
throws `SecurityError` because the frame has an opaque origin.
