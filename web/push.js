// The server decides when to send. Display every push without a network request.
self.addEventListener('push', event => {
  const { body, path } = event.data.json();
  event.waitUntil(self.registration.showNotification('bbflow', {
    body, data: path, icon: '/assets/apple-touch-icon.png',
  }));
});

self.addEventListener('notificationclick', event => {
  event.notification.close();
  const url = new URL(event.notification.data, self.location.origin);
  if (url.origin !== self.location.origin) return;
  event.waitUntil(openChat(url.href));
});

async function openChat(url) {
  const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
  const current = windows.find(client => client.url === url);
  if (current) return current.focus();
  return self.clients.openWindow(url);
}
