/* Регистрация service worker (ADR 0048). Своей кнопки и программного промпта установки нет. */
(function () {
  if (!('serviceWorker' in navigator)) return;
  function register() {
    navigator.serviceWorker.register('/sw.js', { scope: '/', updateViaCache: 'none' }).catch(function () {});
  }
  if (document.readyState === 'complete') register();
  else window.addEventListener('load', register);
})();
