// Runs before package code. Keep the port private and bind the native sender
// before a page can replace MessagePort.prototype.postMessage.
(() => {
  const { page, limits } = document.currentScript.dataset;
  const { pending: capacity, readTimeout, actionTimeout } = JSON.parse(limits);
  const metadata = JSON.parse(decodeURIComponent(page));
  const { port1, port2 } = new MessageChannel();
  const send = port1.postMessage.bind(port1);
  const pending = new Map();
  let sequence = 0;
  let reading;
  port1.onmessage = ({ data }) => {
    const request = pending.get(data.id);
    if (!request) return;
    pending.delete(data.id);
    clearTimeout(request.timer);
    if (data.error) request.reject(new Error(data.error));
    else request.resolve(data.result);
  };
  parent.postMessage("ready", "*", [port2]);

  // A keyboard-activated button also produces a trusted click. Do not count
  // synthetic clicks, a click in the parent or focus alone as an interaction.
  if (metadata.location === "server") {
    window.addEventListener(
      "click",
      (event) => {
        if (event.isTrusted) send("click");
      },
      true,
    );
  }

  function invoke(method, timeout, action) {
    return new Promise((resolve, reject) => {
      if (pending.size >= capacity) throw new Error("rate_limited");
      const id = ++sequence;
      send({ id, method, action });
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error("unavailable"));
      }, timeout);
      pending.set(id, { resolve, reject, timer });
    });
  }

  function get() {
    reading ??= invoke("server.get", readTimeout).finally(() => {
      reading = undefined;
    });
    return reading;
  }

  window.campfire = {
    page: metadata,
    server: {
      get,
      players: async () => (await get()).game_state?.players ?? null,
    },
    actions: {
      run: (id) =>
        typeof id === "string" && id.length <= 64
          ? invoke("actions.run", actionTimeout, id)
          : Promise.reject(new Error("unavailable")),
    },
  };
})();
