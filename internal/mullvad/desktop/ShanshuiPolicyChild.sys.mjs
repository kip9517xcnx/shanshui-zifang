// Enforce the application's per-tab permissions without a content scripting port.
export class ShanshuiPolicyChild extends JSWindowActorChild {
  receiveMessage(message) {
    if (message.name === 'Shanshui:DocumentState') {
      return this.document.readyState;
    }
  }
  get options() {
    const policy = Services.cpmm.sharedData.get('shanshui.tab.' + this.browsingContext.top.browserId);
    if (!policy) return {};
    // Site permissions belong to this preset's original document principal.
    return this.document.nodePrincipal.originNoSuffix === policy.origin ? policy : {};
  }
  handleEvent(event) {
    if (event.type === 'click') {
      if (event.composedTarget?.localName === 'input' && event.composedTarget.type === 'file') {
        event.preventDefault();
        event.stopImmediatePropagation();
      }
      return;
    }
    if (event.type !== 'DOMWindowCreated') return;
    const win = this.contentWindow,
      page = Cu.waiveXrays(win);
    const denied = () => new win.DOMException('Permission denied', 'NotAllowedError');
    const install = (object, name, fn) => {
      if (!object || typeof object[name] !== 'function') return;
      Object.defineProperty(object, name, {
        value: Cu.exportFunction(fn, win),
        configurable: true,
        writable: true
      });
    };
    const devices = win.navigator.mediaDevices;
    if (devices) {
      const getUser = devices.getUserMedia.bind(devices),
        getDisplay = devices.getDisplayMedia?.bind(devices);
      install(page.navigator.mediaDevices, 'getUserMedia', (constraints) => {
        const { allowed, webRTC } = this.options;
        if (
          !webRTC ||
          (constraints?.video && !allowed?.camera) ||
          (constraints?.audio && !allowed?.microphone)
        )
          return win.Promise.reject(denied());
        return getUser(constraints);
      });
      if (getDisplay)
        install(page.navigator.mediaDevices, 'getDisplayMedia', (constraints) =>
          this.options.webRTC ? getDisplay(constraints) : win.Promise.reject(denied())
        );
    }
    const wrapConstructor = (name, traps) => {
      const target = page[name];
      if (typeof target !== 'function') return;
      const handler = Cu.cloneInto(traps, win, { cloneFunctions: true });
      Object.defineProperty(page, name, {
        value: new win.Proxy(target, handler),
        configurable: true,
        writable: true
      });
    };
    for (const name of ['RTCPeerConnection', 'webkitRTCPeerConnection']) {
      const target = page[name];
      if (typeof target !== 'function') continue;
      const handler = Cu.waiveXrays(Cu.createObjectIn(win));
      const deny = Cu.exportFunction(() => { throw denied(); }, win);
      // An allowed native call keeps its original caller. Re-read the policy
      // for each construction, including constructors cached by the document.
      const trap = Cu.exportFunction(() => this.options.webRTC ? undefined : deny, win);
      for (const key of ['construct', 'apply']) Object.defineProperty(handler, key, { get: trap });
      Object.defineProperty(page, name, { value: new win.Proxy(target, handler), configurable: true, writable: true });
    }
    const geo = win.navigator.geolocation;
    if (geo)
      for (const key of ['getCurrentPosition', 'watchPosition']) {
        const original = geo[key].bind(geo);
        install(page.navigator.geolocation, key, (success, failure, opts) => {
          if (this.options.allowed?.geolocation) return original(success, failure, opts);
          if (typeof failure === 'function')
            win.queueMicrotask(() =>
              failure(Cu.cloneInto({ code: 1, message: 'Permission denied', PERMISSION_DENIED: 1 }, win))
            );
          return 0;
        });
      }
    if (page.Notification) {
      const construct = (target, args) => {
        if (!this.options.allowed?.notifications) throw denied();
        return Reflect.construct(target, args);
      };
      const nativeRequest = win.Notification.requestPermission.bind(win.Notification);
      const request = Cu.exportFunction(
        () => (this.options.allowed?.notifications ? nativeRequest() : win.Promise.resolve('denied')),
        win
      );
      wrapConstructor('Notification', {
        construct,
        get: (target, key) => {
          if (key === 'permission' && !this.options.allowed?.notifications) return 'denied';
          if (key === 'requestPermission') return request;
          return Reflect.get(target, key, target);
        }
      });
    }
    const clipboard = page.Clipboard?.prototype;
    if (clipboard?.readText) {
      // No apply trap on an allowed call: Gecko sees the original content caller
      // and performs its own activation, focus and paste confirmation.
      const handler = Cu.waiveXrays(Cu.createObjectIn(win));
      const reject = Cu.exportFunction(() => win.Promise.reject(denied()), win);
      Object.defineProperty(handler, 'apply', {
        get: Cu.exportFunction(() => {
          return this.options.allowed?.clipboard ? undefined : reject;
        }, win)
      });
      Object.defineProperty(clipboard, 'readText', { value: new win.Proxy(clipboard.readText, handler), configurable: false, writable: false });
      install(clipboard, 'read', () => win.Promise.reject(denied()));
    }
    for (const name of ['showOpenFilePicker', 'showSaveFilePicker', 'showDirectoryPicker'])
      install(page, name, () => win.Promise.reject(denied()));
  }
}
