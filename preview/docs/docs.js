/* Интерактив для макета в вёрстке vfrtn.png.
   Только поведение оболочки: поиск, копирование ссылки, оглавление, раскрытие меню. */

(function () {
  "use strict";

  /* ---------- Поиск: Ctrl+K / Cmd+K ---------- */

  var search = document.querySelector(".search input");

  document.addEventListener("keydown", function (event) {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") {
      event.preventDefault();
      if (search) {
        search.focus();
        search.select();
      }
    }
  });

  /* ---------- Выбор языка ---------- */

  var langToggle = document.querySelector("[data-lang-toggle]");
  var langMenu = document.querySelector("[data-lang-menu]");
  var langLabel = document.querySelector("[data-lang-label]");

  function closeLang() {
    if (!langMenu) return;
    langMenu.hidden = true;
    if (langToggle) langToggle.setAttribute("aria-expanded", "false");
  }

  if (langToggle && langMenu) {
    langToggle.addEventListener("click", function () {
      var open = langMenu.hidden;
      langMenu.hidden = !open;
      langToggle.setAttribute("aria-expanded", String(open));
    });

    langMenu.addEventListener("click", function (event) {
      var button = event.target.closest("[data-locale]");
      if (!button) return;
      langMenu.querySelectorAll("[data-locale]").forEach(function (item) {
        item.setAttribute("aria-pressed", String(item === button));
      });
      if (langLabel) langLabel.textContent = button.textContent.trim();
      closeLang();
    });

    document.addEventListener("click", function (event) {
      if (!langMenu.hidden && !event.target.closest(".lang")) closeLang();
    });
  }

  /* ---------- Копирование адреса страницы ---------- */

  var copyLabel = document.querySelector("[data-copy-label]");
  var copyButton = document.querySelector("[data-copy-page]");
  var copyMenuToggle = document.querySelector("[data-copy-menu-toggle]");

  function flash(text) {
    if (!copyLabel) return;
    var original = copyLabel.textContent;
    copyLabel.textContent = text;
    window.setTimeout(function () {
      copyLabel.textContent = original;
    }, 1800);
  }

  function copy(text, done) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done, function () {
        fallbackCopy(text, done);
      });
      return;
    }
    fallbackCopy(text, done);
  }

  function fallbackCopy(text, done) {
    var area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    try {
      document.execCommand("copy");
      done();
    } catch (error) {
      /* копирование недоступно — молча оставляем исходную подпись */
    }
    document.body.removeChild(area);
  }

  if (copyButton) {
    copyButton.addEventListener("click", function () {
      copy(window.location.href, function () {
        flash("Адрес скопирован");
      });
    });
  }

  if (copyMenuToggle) {
    copyMenuToggle.addEventListener("click", function () {
      var open = copyMenuToggle.getAttribute("aria-expanded") !== "true";
      copyMenuToggle.setAttribute("aria-expanded", String(open));
    });
  }

  /* ---------- Раскрытие групп в боковом меню ---------- */

  document.querySelectorAll("[data-expander]").forEach(function (button) {
    button.addEventListener("click", function () {
      var open = button.getAttribute("aria-expanded") === "true";
      button.setAttribute("aria-expanded", String(!open));
      var sub = button.nextElementSibling;
      if (sub && sub.classList.contains("side-sub")) sub.hidden = open;
    });
  });

  /* ---------- Оглавление: сворачивание и подсветка активного пункта ---------- */

  var tocToggle = document.querySelector("[data-toc-toggle]");
  var tocList = document.querySelector("[data-toc-list]");

  if (tocToggle && tocList) {
    tocToggle.addEventListener("click", function () {
      var open = tocToggle.getAttribute("aria-expanded") !== "true";
      tocToggle.setAttribute("aria-expanded", String(open));
      tocList.hidden = !open;
    });
  }

  var tocLinks = tocList ? Array.prototype.slice.call(tocList.querySelectorAll('a[href^="#"]')) : [];
  var headings = tocLinks
    .map(function (link) {
      var id = link.getAttribute("href").slice(1);
      var node = id ? document.getElementById(id) : null;
      return node ? { link: link, node: node } : null;
    })
    .filter(Boolean);

  if (headings.length && "IntersectionObserver" in window) {
    var visible = new Map();

    var observer = new IntersectionObserver(
      function (entries) {
        entries.forEach(function (entry) {
          if (entry.isIntersecting) {
            visible.set(entry.target.id, entry.target);
          } else {
            visible.delete(entry.target.id);
          }
        });

        var current = null;
        headings.forEach(function (item) {
          if (visible.has(item.node.id)) current = item;
        });
        if (!current) return;

        tocLinks.forEach(function (link) {
          link.classList.remove("current");
          if (link.getAttribute("aria-current")) link.removeAttribute("aria-current");
        });
        current.link.classList.add("current");
        current.link.setAttribute("aria-current", "true");
      },
      { rootMargin: "-104px 0px -70% 0px", threshold: 0 }
    );

    headings.forEach(function (item) {
      observer.observe(item.node);
    });
  }

  /* ---------- Мобильное меню ---------- */

  var mobileMenu = document.querySelector("[data-mobile-menu]");
  var side = document.getElementById("side");

  if (mobileMenu && side) {
    mobileMenu.addEventListener("click", function () {
      var open = mobileMenu.getAttribute("aria-expanded") === "true";
      mobileMenu.setAttribute("aria-expanded", String(!open));
      side.hidden = open;
    });
  }

  /* ---------- Кнопка «Спросить редактора» ---------- */

  var assist = document.querySelector("[data-assist]");

  if (assist) {
    assist.addEventListener("click", function () {
      assist.setAttribute("aria-pressed", "true");
      var label = assist.querySelector("span");
      var original = label ? label.textContent : "";
      if (label) label.textContent = "Открыт редактор";
      window.setTimeout(function () {
        if (label) label.textContent = original;
        assist.removeAttribute("aria-pressed");
      }, 1800);
    });
  }
})();
