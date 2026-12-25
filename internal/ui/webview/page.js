(() => {
  // Taken before the page runs, so what it does to these names later changes nothing here.
  const handlers = window.webkit.messageHandlers.fazai;
  const post = handlers.postMessage.bind(handlers);
  const { stringify, parse } = JSON;
  const MAX = 1 << 20;
  const waiting = [];
  let handler = null;

  const deliver = (value) => {
    try {
      handler(value);
    } catch (e) {
      setTimeout(() => { throw e; });
    }
  };
  const fazai = {
    send(value) {
      const text = stringify(value);
      if (text === undefined) throw new TypeError("fazai.send needs a value that JSON can hold");
      if (text.length > MAX) throw new RangeError("fazai.send takes 1 MB at most");
      post(text);
    },
    get onmessage() { return handler; },
    set onmessage(fn) {
      handler = typeof fn === "function" ? fn : null;
      while (handler && waiting.length) deliver(waiting.shift());
    },
  };
  Object.defineProperty(window, "fazai", { value: Object.freeze(fazai) });
  Object.defineProperty(window, "__fazaiReceive", {
    value(text) {
      const value = parse(text);
      if (handler) deliver(value);
      else if (waiting.length < 100) waiting.push(value);
    },
  });
})();
