const siteDocument = self.origin === new URL({{origin}}).origin;
const allowed = siteDocument ? {{permissions}} : {};
const reject = () => Promise.reject(new DOMException('Permission denied by ShanShui', 'NotAllowedError'));
if (navigator.mediaDevices) {
  const original = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
  Object.defineProperty(navigator.mediaDevices, 'getUserMedia', {value: (constraints) => {
    if ((constraints?.video && !allowed.camera) || (constraints?.audio && !allowed.microphone)) return reject();
    return original(constraints);
  }, writable: true, configurable: true});
}
if (navigator.geolocation) {
  for (const method of ['getCurrentPosition', 'watchPosition']) {
    const original = navigator.geolocation[method].bind(navigator.geolocation);
    Object.defineProperty(navigator.geolocation, method, {value: (...args) => {
      if (allowed.geolocation) return original(...args);
      if (args[1]) queueMicrotask(() => args[1]({code: 1, message: 'Permission denied', PERMISSION_DENIED: 1}));
      return 0;
    }, writable: true, configurable: true});
  }
}
if (window.Notification) {
  const NativeNotification = window.Notification;
  Object.defineProperty(window, 'Notification', {value: new Proxy(NativeNotification, {
    construct(target, args) {
      if (!allowed.notifications) throw new DOMException('Permission denied by ShanShui', 'NotAllowedError');
      return Reflect.construct(target, args);
    },
    get(target, key) {
      if (key === 'permission' && !allowed.notifications) return 'denied';
      if (key === 'requestPermission') return () => allowed.notifications ? target.requestPermission() : Promise.resolve('denied');
      return Reflect.get(target, key);
    }
  }), writable: true, configurable: true});
}
// This diagnostic preload runs in the content realm, not in the browser chrome.
Object.defineProperty(window, '__shanshuiPermissionUpdate', {value: (permissions) => {
  if (siteDocument) {
    for (const key of ['camera', 'microphone', 'geolocation', 'notifications', 'clipboard']) allowed[key] = !!permissions[key];
  }
}, writable: true, configurable: true});
if (window.Clipboard) {
  const prototype = Clipboard.prototype;
  const readText = prototype.readText;
  Object.defineProperty(prototype, 'readText', {value: function() {
    return allowed.clipboard ? readText.call(this) : reject();
  }, configurable: false, writable: false});
  if (prototype.read) Object.defineProperty(prototype, 'read', {value: reject});
}

for (const name of ['showOpenFilePicker','showSaveFilePicker','showDirectoryPicker']) {
  if (typeof window[name] === 'function') window[name] = reject;
}
addEventListener('click', event => {
  if (event.target?.tagName === 'INPUT' && event.target.type === 'file') {
    event.preventDefault();
    event.stopImmediatePropagation();
  }
}, true);
