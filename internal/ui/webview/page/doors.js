(() => {
  // What the content policy has no word for and WebKitGTK has turned off in its settings. Taken
  // out of every window and frame before any script of the page runs.
  const off = (from, names) => {
    for (const name of names) {
      try { delete from[name]; } catch (e) {}
      if (name in from) {
        try { Object.defineProperty(from, name, { value: undefined, configurable: false }); } catch (e) {}
      }
    }
  };
  off(window, ["RTCPeerConnection", "webkitRTCPeerConnection", "RTCDataChannel", "RTCIceTransport", "WebTransport", "WebSocketStream",
    "SharedWorker", "PushManager", "Notification", "PresentationRequest", "PaymentRequest", "IdleDetector", "EyeDropper", "BackgroundFetchManager",
    "showOpenFilePicker", "showSaveFilePicker", "showDirectoryPicker", "queryLocalFonts", "getScreenDetails", "documentPictureInPicture"]);
  if (window.Navigator) {
    off(Navigator.prototype, ["clipboard", "serviceWorker", "mediaDevices", "getUserMedia", "webkitGetUserMedia", "geolocation", "share", "canShare",
      "bluetooth", "usb", "hid", "serial", "credentials", "contacts", "wakeLock", "locks", "keyboard", "requestMIDIAccess", "xr", "sendBeacon",
      "registerProtocolHandler", "unregisterProtocolHandler", "getInstalledRelatedApps", "requestMediaKeySystemAccess", "storage", "windowControlsOverlay"]);
  }
  if (window.Element) off(Element.prototype, ["requestFullscreen", "webkitRequestFullscreen", "webkitRequestFullScreen", "requestPointerLock"]);
  if (window.HTMLVideoElement) off(HTMLVideoElement.prototype, ["requestPictureInPicture", "webkitSetPresentationMode"]);
  const run = Document.prototype.execCommand;
  Document.prototype.execCommand = function (name, ...rest) {
    return /^(copy|cut|paste)/i.test(String(name)) ? false : run.call(this, name, ...rest);
  };
  addEventListener("contextmenu", (e) => e.preventDefault(), true);
  // First in line at the window, so no key reaches a page that may have none.
  if (!KEYS) for (const t of ["keydown", "keypress", "keyup", "beforeinput"]) {
    addEventListener(t, (e) => { e.preventDefault(); e.stopImmediatePropagation(); }, true);
  }
  try {
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(":where(:root) { color-scheme: " + SCHEME + "; }"); // weaker than anything the page says
    document.adoptedStyleSheets = [sheet];
  } catch (e) {}
})();
