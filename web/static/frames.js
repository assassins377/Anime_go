// Лайтбокс галереи кадров (ADR 0073): нативный dialog, без сторонних библиотек.
(function () {
  var row = document.querySelector(".frame-row");
  var dialog = document.getElementById("lightbox");
  if (!row || !dialog) return;
  var buttons = [].slice.call(row.querySelectorAll("[data-frame]"));
  if (!buttons.length) return;
  var img = document.getElementById("light-img");
  var closeBtn = document.getElementById("light-close");
  var prevBtn = document.getElementById("light-prev");
  var nextBtn = document.getElementById("light-next");
  var index = 0;

  function show(i) {
    index = (i + buttons.length) % buttons.length;
    var btn = buttons[index];
    var thumb = btn.querySelector("img");
    img.src = btn.getAttribute("data-full") || (thumb && thumb.src) || "";
    img.alt = (thumb && thumb.alt) || "";
    if (prevBtn) prevBtn.disabled = buttons.length < 2;
    if (nextBtn) nextBtn.disabled = buttons.length < 2;
  }

  function openAt(i) {
    show(i);
    if (typeof dialog.showModal === "function") dialog.showModal();
    else dialog.setAttribute("open", "");
    if (closeBtn) closeBtn.focus();
  }

  function close() {
    if (typeof dialog.close === "function") dialog.close();
    else dialog.removeAttribute("open");
  }

  buttons.forEach(function (btn, i) {
    btn.addEventListener("click", function () { openAt(i); });
  });
  if (closeBtn) closeBtn.addEventListener("click", close);
  if (prevBtn) prevBtn.addEventListener("click", function () { show(index - 1); });
  if (nextBtn) nextBtn.addEventListener("click", function () { show(index + 1); });
  dialog.addEventListener("click", function (ev) {
    if (ev.target === dialog) close();
  });
  dialog.addEventListener("keydown", function (ev) {
    if (!dialog.open) return;
    if (ev.key === "ArrowLeft") { ev.preventDefault(); show(index - 1); }
    else if (ev.key === "ArrowRight") { ev.preventDefault(); show(index + 1); }
    else if (ev.key === "Home") { ev.preventDefault(); show(0); }
    else if (ev.key === "End") { ev.preventDefault(); show(buttons.length - 1); }
  });
})();
