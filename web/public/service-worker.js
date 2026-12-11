// Notification delivery only: never intercept requests or cache panel data.
self.addEventListener("push", (event) => {
  let id;
  try {
    id = event.data?.json()?.id;
  } catch {
    // Even a malformed push gets a generic, user-visible notification.
  }
  const portuguese = self.navigator.language.toLowerCase().startsWith("pt");
  event.waitUntil(
    self.registration.showNotification("Campfire", {
      body: portuguese
        ? "Nova notificação na sua caixa de entrada."
        : "You have a new inbox notification.",
      icon: "/icons/app-192.png",
      ...(Number.isSafeInteger(id) && id > 0
        ? { tag: `campfire-notification-${id}` }
        : {}),
    }),
  );
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  // Never trust a destination in notification data. Only reuse a panel window,
  // not a public status page or another application on the same origin.
  const inbox = new URL("/#notifications", self.location.origin);
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({
        type: "window",
        includeUncontrolled: true,
      });
      for (const client of windows) {
        const url = new URL(client.url);
        if (url.origin !== inbox.origin || url.pathname !== "/") continue;
        const target =
          client.url === inbox.href
            ? client
            : await client.navigate(inbox.href);
        if (target) return target.focus();
      }
      return self.clients.openWindow(inbox.href);
    })(),
  );
});
