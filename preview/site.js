const dict = {
  ru: {
    langLabel: "Русский", searchLabel: "Поиск по сайту", searchPh: "Поиск...", register: "Регистрация", login: "ВОЙТИ",
    home: "Главная", catalog: "Каталог", genres: "Жанры", posts: "Статьи", tv: "TV Сериал", film: "фильм",
    title: "Необыкновенный неудачник: Дневник переродившегося S-ранга — трейлеры",
    fallback: "Отдельного английского названия нет. Показан синоним.",
    aliases: "Другие названия:", noRating: "Нет оценок", noComments: "Нет комментариев",
    tvChip: "ТВ Сериал", statusChip: "Анонсировано", epsChip: "Эпизоды: 12",
    studios: "Студии:", genresLabel: "Жанры:", covers: "Обложки",
    g1: "Детектив", g2: "Повседневность", g3: "Приключения", g4: "Спорт", g5: "Триллер",
    bookmark: "В закладки", notify: "Уведомлять о сериях", report: "Пожаловаться на тайтл",
    descTitle: "Описание",
    desc: "История ученика, которого в академии считали безнадёжным. После гибели он оказывается в первом дне учёбы с памятью о будущем и печатью S-ранга, о которой нельзя говорить. На сайте тайтл ещё в статусе анонса: трейлер указан внешней ссылкой, серии не открыты.",
    trailer: "Трейлер", trailerNote: "Внешняя ссылка. Ролик на страницу не встраивается.",
    scoreTitle: "Оценка", scoreLabel: "Оценка:", yourScore: "Ваша оценка",
    scoreHint: "Гость оценку не сохраняет. После входа её можно поставить, изменить или снять.",
    epTitle: "Серии", epEmpty: "Запланировано 12 серий. Пока ни одна не опубликована, поэтому плеер не открывается.",
    relTitle: "Связанные тайтлы", rel1: "Пепел академии", rel1meta: "2024 · Вышел · сиквел",
    rel2: "Черновик героя", rel2meta: "2026 · Анонсировано · сайд-стори",
    commentsTitle: "Комментарии", commentsEmpty: "Комментариев пока нет.",
    commentLabel: "Комментарий", send: "Отправить",
    commentHint: "Чтобы отправить комментарий, войдите. Длина текста — от 2 до 5000 символов.",
    terms: "Условия использования", privacy: "Политика конфиденциальности", cookies: "Файлы cookie",
    community: "Правила сообщества", copyright: "Правообладателям",
    exampleNote: "Статический пример.",
    errHome: "На главную",
    err401h: "Нужен вход", err401p: "Чтобы открыть эту страницу, войдите.", err401a: "Войти",
    err403h: "Нет доступа", err403p: "Этой роли действие недоступно.",
    err404h: "Такой страницы нет", err404p: "Проверьте адрес или откройте каталог.", err404a: "Открыть каталог",
    err410h: "Материал снят", err410p: "По этому адресу он не вернётся.",
    err429h: "Слишком много запросов", err429p: "Подождите и повторите.", err429a: "Повторить",
    err500h: "Страница не собралась", err500p: "Сервер не смог собрать страницу.",
    errMaintK: "Обслуживание", errMaintH: "Сайт временно закрыт", errMaintP: "Уже открытые сессии сохранятся.",
    passTitle: "Введите ваш пароль", emailLabel: "Адрес электронной почты", edit: "Редактировать",
    passLabel: "Пароль", forgot: "Забыли пароль?", continue: "Продолжить",
    emailTitle: "Введите адрес электронной почты", backLogin: "Ко входу", newPass: "Новый пароль",
    passHint: "От 12 до 128 символов. Вставка из менеджера паролей не блокируется.",
    haveAccount: "Уже есть аккаунт", backSite: "На сайт",
    legalStub: "Текст документа в этот пример не входит.",
    cookieStub: "Необходимые cookie для входа и безопасности работают всегда. Аналитика включается только после согласия.",
    showPass: "Показать пароль", hidePass: "Скрыть пароль", close: "Закрыть",
    passShort: "Пароль должен быть не короче 12 символов.",
    passDemo: "Это пример экрана: вход не выполняется.",
    forgotDemo: "Письмо для сброса в примере не отправляется. Существование адреса не раскрывается.",
    emailBad: "Нужен адрес с символом @.",
    joinBad: "Укажите адрес и пароль от 12 до 128 символов.",
    joinDemo: "Аккаунт в примере не создаётся.",
    savedDemo: "Это пример: данные не сохраняются.",
    cookieSaved: "Выбор cookie сохранён в этом браузере для примера.",
    watch: "Смотреть", seekLabel: "Позиция", play: "Пуск", pause: "Пауза",
    mute: "Выключить звук", unmute: "Включить звук",
    theaterOn: "Театральный режим", theaterOff: "Режим по умолчанию",
    skipOpening: "Пропустить опенинг", skipEnding: "Пропустить эндинг",
    skippedOpening: "Опенинг пропущен", skippedEnding: "Эндинг пропущен",
    volume: "Громкость", nextEpisode: "Следующая серия",
    quality: "Качество", speed: "Скорость", audio: "Звук",
    qualityAuto: "Авто", rateNormal: "Обычная", rate125: "1.25×", rate15: "1.5×",
    audioOriginal: "Оригинал", audioRu: "Русский",
    captions: "Субтитры", settings: "Настройки",
    fullscreen: "На весь экран", exitFull: "Выйти из полноэкранного режима"
  },
  en: {
    langLabel: "English", searchLabel: "Search the site", searchPh: "Search...", register: "Register", login: "SIGN IN",
    home: "Home", catalog: "Catalog", genres: "Genres", posts: "Posts", tv: "TV series", film: "movie",
    title: "S-Rank Cheat Majutsushi Boukenroku",
    fallback: "No separate English title is stored. A synonym is shown.",
    aliases: "Other titles:", noRating: "No ratings", noComments: "No comments",
    tvChip: "TV series", statusChip: "Announced", epsChip: "Episodes: 12",
    studios: "Studios:", genresLabel: "Genres:", covers: "Covers",
    g1: "Detective", g2: "Slice of life", g3: "Adventure", g4: "Sports", g5: "Thriller",
    bookmark: "Save", notify: "Notify about episodes", report: "Report this title",
    descTitle: "Description",
    desc: "A student everyone at the academy had written off dies and wakes on the first day of school with his memory intact and an S-rank seal he must not name. The title is still announced: the trailer is an external link, and no episodes are open.",
    trailer: "Trailer", trailerNote: "External link. The video is not embedded.",
    scoreTitle: "Rating", scoreLabel: "Rating:", yourScore: "Your rating",
    scoreHint: "A guest rating is not saved. After signing in it can be set, changed, or cleared.",
    epTitle: "Episodes", epEmpty: "Twelve episodes are planned. None are published, so the player does not open.",
    relTitle: "Related titles", rel1: "Academy Ash", rel1meta: "2024 · Finished · sequel",
    rel2: "The Hero's Draft", rel2meta: "2026 · Announced · side story",
    commentsTitle: "Comments", commentsEmpty: "No comments yet.",
    commentLabel: "Comment", send: "Send",
    commentHint: "Sign in to comment. Length is 2 to 5000 characters.",
    terms: "Terms of use", privacy: "Privacy policy", cookies: "Cookies",
    community: "Community rules", copyright: "Copyright",
    exampleNote: "Static example.",
    errHome: "Home",
    err401h: "Sign in to continue", err401p: "Sign in to open this page.", err401a: "Sign in",
    err403h: "No access", err403p: "This role cannot do that.",
    err404h: "This page is not here", err404p: "Check the address or open the catalog.", err404a: "Open catalog",
    err410h: "This is gone", err410p: "It will not come back at this address.",
    err429h: "Too many requests", err429p: "Wait and try again.", err429a: "Try again",
    err500h: "The page did not load", err500p: "The server could not build the page.",
    errMaintK: "Maintenance", errMaintH: "The site is temporarily closed", errMaintP: "Sessions that are already open will stay.",
    passTitle: "Enter your password", emailLabel: "Email address", edit: "Edit",
    passLabel: "Password", forgot: "Forgot password?", continue: "Continue",
    emailTitle: "Enter your email", backLogin: "Back to sign in", newPass: "New password",
    passHint: "12 to 128 characters. Pasting from a password manager is allowed.",
    haveAccount: "Already have an account", backSite: "Back to the site",
    legalStub: "The document text is not part of this example.",
    cookieStub: "Essential sign-in and security cookies always work. Analytics starts only after consent.",
    showPass: "Show password", hidePass: "Hide password", close: "Close",
    passShort: "Use at least 12 characters.",
    passDemo: "This is a sample screen: sign-in does not run.",
    forgotDemo: "The reset email is not sent here, and the screen does not reveal whether the address exists.",
    emailBad: "Enter an address that contains @.",
    joinBad: "Enter an address and a password of 12 to 128 characters.",
    joinDemo: "An account is not created in this example.",
    savedDemo: "This is a sample: nothing is saved.",
    cookieSaved: "Cookie choice is stored in this browser for the sample.",
    watch: "Watch", seekLabel: "Position", play: "Play", pause: "Pause",
    mute: "Mute", unmute: "Unmute",
    theaterOn: "Theater mode", theaterOff: "Default view",
    skipOpening: "Skip opening", skipEnding: "Skip ending",
    skippedOpening: "Opening skipped", skippedEnding: "Ending skipped",
    volume: "Volume", nextEpisode: "Next episode",
    quality: "Quality", speed: "Playback speed", audio: "Audio",
    qualityAuto: "Auto", rateNormal: "Normal", rate125: "1.25×", rate15: "1.5×",
    audioOriginal: "Original", audioRu: "Russian",
    captions: "Subtitles", settings: "Settings",
    fullscreen: "Full screen", exitFull: "Exit full screen"
  }
};

let locale = "ru";
try { locale = localStorage.getItem("anime-locale") === "en" ? "en" : "ru"; } catch (e) { locale = "ru"; }

function safeReturnTo() {
  const raw = new URLSearchParams(location.search).get("return_to") || "";
  if (!raw.startsWith("/") || raw.startsWith("//")) return "";
  try {
    if (location.protocol === "file:") {
      const target = new URL(raw, location.href);
      const allowedRoot = new URL("../", location.href).pathname;
      return target.protocol === "file:" && target.pathname.startsWith(allowedRoot) ? target.href : "";
    }
    const target = new URL(raw, location.origin);
    return target.origin === location.origin ? target.pathname + target.search + target.hash : "";
  } catch (e) {
    return "";
  }
}

function paintAgeBadges(root) {
  const scope = root || document;
  scope.querySelectorAll(".age, .age-mini").forEach((el) => {
    if (el.closest("select")) return;
    const value = el.textContent.trim();
    if (/^(0|6|12|16|18)\+$/.test(value)) el.dataset.age = value;
  });
}

function ratingStarClass(value) {
  if (!(value >= 1) || value > 10) return "star-none";
  if (value < 3) return "star-low";
  if (value < 5) return "star-mid";
  if (value < 7) return "star-warm";
  if (value < 9) return "star-good";
  return "star-top";
}

function paintCardStars(root) {
  const scope = root || document;
  scope.querySelectorAll(".card-score").forEach((el) => {
    if (el.querySelector(".rate-star")) return;
    const text = el.textContent.trim();
    const match = text.match(/^★\s*(\d+(?:[.,]\d+)?)(?:\s*(\([^)]+\)))?$/);
    const star = document.createElement("span");
    star.className = "rate-star";
    star.setAttribute("aria-hidden", "true");
    star.textContent = "★";
    el.replaceChildren();
    if (!match) {
      star.classList.add("star-none");
      el.append(star);
      if (text) el.append(" " + text);
      return;
    }
    star.classList.add(ratingStarClass(Number(match[1].replace(",", "."))));
    el.append(star, " " + match[1]);
    if (match[2]) {
      const count = document.createElement("span");
      count.className = "count";
      count.textContent = " " + match[2];
      el.append(count);
    }
  });
}

function paintReleaseStatus(root) {
  const scope = root || document.body;
  if (!scope) return;
  const walker = document.createTreeWalker(scope, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent || parent.closest("select, script, style, textarea")) return NodeFilter.FILTER_REJECT;
      if (parent.classList.contains("is-out") || parent.classList.contains("is-on")) return NodeFilter.FILTER_REJECT;
      return /Вышел|Выходит|Finished|Ongoing/.test(node.nodeValue) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_REJECT;
    }
  });
  const nodes = [];
  while (walker.nextNode()) nodes.push(walker.currentNode);
  nodes.forEach((node) => {
    const text = node.nodeValue;
    const pattern = /Выходит|Вышел|Ongoing|Finished/g;
    const fragment = document.createDocumentFragment();
    let last = 0;
    let match;
    while ((match = pattern.exec(text))) {
      fragment.append(text.slice(last, match.index));
      const mark = document.createElement("span");
      mark.className = match[0] === "Выходит" || match[0] === "Ongoing" ? "is-on" : "is-out";
      mark.textContent = match[0];
      fragment.append(mark);
      last = match.index + match[0].length;
    }
    fragment.append(text.slice(last));
    node.parentNode.replaceChild(fragment, node);
  });
}

function setLocale(next) {
  locale = next === "en" ? "en" : "ru";
  try { localStorage.setItem("anime-locale", locale); } catch (e) {}
  document.documentElement.lang = locale;
  document.querySelectorAll("[data-i18n]").forEach((el) => {
    const value = dict[locale][el.dataset.i18n];
    if (value != null) el.textContent = value;
  });
  document.querySelectorAll("[data-i18n-placeholder]").forEach((el) => {
    const value = dict[locale][el.dataset.i18nPlaceholder];
    if (value != null) el.placeholder = value;
  });
  document.querySelectorAll("[data-locale]").forEach((el) => {
    el.setAttribute("aria-pressed", String(el.dataset.locale === locale));
  });
  const fallback = document.querySelector(".fallback");
  if (fallback) fallback.hidden = locale === "ru";
  document.querySelectorAll("details.lang").forEach((el) => { el.open = false; });
  const toggle = document.getElementById("toggle-pass");
  const password = document.getElementById("password");
  if (toggle && password) toggle.setAttribute("aria-label", password.type === "password" ? dict[locale].showPass : dict[locale].hidePass);
  paintReleaseStatus(document.body);
  paintAgeBadges(document.body);
  paintCardStars(document.body);
  if (typeof armAdultCards === "function") armAdultCards();
  if (typeof window.refreshPlayerChrome === "function") window.refreshPlayerChrome();
}

document.querySelectorAll("[data-locale]").forEach((button) => {
  button.addEventListener("click", () => setLocale(button.dataset.locale));
});
setLocale(locale);

const subnav = document.getElementById("subnav");
const menuBtn = document.querySelector(".menu-open");
const overlay = document.querySelector(".overlay");
function setMenu(open) {
  if (!subnav || !menuBtn) return;
  subnav.classList.toggle("open", open);
  menuBtn.setAttribute("aria-expanded", String(open));
  if (overlay) overlay.hidden = !open;
}
if (menuBtn && subnav) menuBtn.addEventListener("click", () => setMenu(!subnav.classList.contains("open")));

const account = document.querySelector(".user-menu");
const accountBtn = account && account.querySelector(".avatar-btn");
const accountMenu = account && account.querySelector(".account-menu");
function setAccount(open) {
  if (!accountBtn || !accountMenu) return;
  accountMenu.hidden = !open;
  accountBtn.setAttribute("aria-expanded", String(open));
  if (open) {
    setMenu(false);
    const first = accountMenu.querySelector("a");
    if (first) first.focus();
    if (overlay && window.matchMedia("(max-width: 767px)").matches) overlay.hidden = false;
  } else if (overlay && !(subnav && subnav.classList.contains("open"))) {
    overlay.hidden = true;
  }
}
if (accountBtn && accountMenu) {
  accountBtn.addEventListener("click", () => setAccount(accountMenu.hidden));
  accountMenu.addEventListener("keydown", (event) => {
    if (event.key !== "Tab" || accountMenu.hidden) return;
    const items = [...accountMenu.querySelectorAll("a")];
    if (!items.length) return;
    const first = items[0];
    const last = items[items.length - 1];
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  });
}
if (overlay) overlay.addEventListener("click", () => { setMenu(false); setAccount(false); });

const search = document.querySelector(".search");
const searchBtn = document.querySelector(".search-open");
if (searchBtn && search) {
  searchBtn.addEventListener("click", () => {
    const open = search.classList.toggle("open");
    searchBtn.setAttribute("aria-expanded", String(open));
    if (open) search.querySelector("input").focus();
  });
}

document.addEventListener("keydown", (event) => {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k") {
    const input = document.querySelector(".search input");
    if (!input || !search) return;
    event.preventDefault();
    search.classList.add("open");
    input.focus();
  }
  if (event.key === "Escape") {
    const accountWasOpen = accountMenu && !accountMenu.hidden;
    setMenu(false);
    setAccount(false);
    if (accountWasOpen && accountBtn) accountBtn.focus();
  }
});

document.addEventListener("click", (event) => {
  document.querySelectorAll("details.lang[open]").forEach((el) => {
    if (!el.contains(event.target)) el.open = false;
  });
  if (account && accountMenu && !accountMenu.hidden && !account.contains(event.target)) setAccount(false);
});

document.querySelectorAll("[data-toggle]").forEach((button) => {
  button.addEventListener("click", () => {
    const panel = document.querySelector(button.dataset.toggle);
    if (!panel) return;
    panel.classList.toggle("open");
    button.setAttribute("aria-expanded", String(panel.classList.contains("open")));
  });
});

function bindFilled(input, field) {
  if (!input || !field) return;
  const sync = () => field.classList.toggle("filled", input.value.length > 0);
  input.addEventListener("input", sync);
  sync();
}
bindFilled(document.getElementById("password"), document.getElementById("pass-field"));
bindFilled(document.getElementById("email-input"), document.getElementById("email-field"));
bindFilled(document.getElementById("join-email"), document.getElementById("join-email-field"));
bindFilled(document.getElementById("join-pass"), document.getElementById("join-pass-field"));
bindFilled(document.getElementById("otp"), document.getElementById("otp-field"));
bindFilled(document.getElementById("recovery"), document.getElementById("recovery-field"));

const password = document.getElementById("password");
const toggle = document.getElementById("toggle-pass");
if (password && toggle) {
  if (document.body.dataset.auth === "none") password.focus();
  toggle.addEventListener("click", () => {
    const show = password.type === "password";
    password.type = show ? "text" : "password";
    toggle.setAttribute("aria-pressed", String(show));
    toggle.setAttribute("aria-label", show ? dict[locale].hidePass : dict[locale].showPass);
  });
}
const passForm = document.getElementById("password-form");
if (passForm) {
  passForm.addEventListener("submit", (event) => {
    event.preventDefault();
    const status = document.getElementById("pass-status");
    status.hidden = false;
    const value = password.value;
    if (value === "000000000000") {
      const next = new URL("twofa.html", location.href);
      const returnTo = safeReturnTo();
      if (returnTo) next.searchParams.set("return_to", returnTo);
      location.href = next.href;
      return;
    }
    const returnTo = safeReturnTo();
    if (value.length >= 12 && returnTo) {
      location.href = returnTo;
      return;
    }
    status.textContent = value.length > 0 && value.length < 12 ? dict[locale].passShort : dict[locale].passDemo;
  });
}
const showRecovery = document.getElementById("show-recovery");
const recoveryField = document.getElementById("recovery-field");
if (showRecovery && recoveryField) {
  showRecovery.addEventListener("click", () => {
    recoveryField.hidden = false;
    const input = recoveryField.querySelector("input");
    if (input) input.focus();
  });
}
const emailForm = document.getElementById("email-form");
if (emailForm) {
  emailForm.addEventListener("submit", (event) => {
    event.preventDefault();
    const value = document.getElementById("email-input").value.trim();
    const status = document.getElementById("email-status");
    if (!value.includes("@") || value.startsWith("@") || value.endsWith("@")) {
      status.hidden = false;
      status.textContent = dict[locale].emailBad;
      return;
    }
    const next = new URL("login-password.html", location.href);
    next.searchParams.set("email", value);
    const returnTo = safeReturnTo();
    if (returnTo) next.searchParams.set("return_to", returnTo);
    location.href = next.href;
  });
}
const joinForm = document.getElementById("join-form");
if (joinForm) {
  joinForm.addEventListener("submit", (event) => {
    event.preventDefault();
    const email = document.getElementById("join-email").value.trim();
    const pass = document.getElementById("join-pass").value;
    const status = document.getElementById("join-status");
    status.hidden = false;
    status.textContent = !email.includes("@") || pass.length < 12 || pass.length > 128 ? dict[locale].joinBad : dict[locale].joinDemo;
  });
}
document.querySelectorAll("[data-static-form]").forEach((form) => {
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const status = form.querySelector(".form-status");
    if (status) {
      status.hidden = false;
      const submitter = event.submitter;
      status.textContent = (submitter && submitter.dataset.message) || form.dataset.message || dict[locale].savedDemo;
    }
  });
});

const cookieBtn = document.getElementById("cookie-open");
const cookieDialog = document.getElementById("cookie-dialog");
if (cookieBtn && cookieDialog) {
  cookieBtn.addEventListener("click", () => cookieDialog.showModal());
  cookieDialog.querySelector("[data-close]").addEventListener("click", () => cookieDialog.close());
  cookieDialog.querySelector("form").addEventListener("submit", (event) => {
    event.preventDefault();
    const analytics = cookieDialog.querySelector("[name=analytics]").checked;
    try { localStorage.setItem("anime-analytics", analytics ? "1" : "0"); } catch (e) {}
    const status = document.getElementById("cookie-status");
    if (status) {
      status.hidden = false;
      status.textContent = dict[locale].cookieSaved;
    }
    cookieDialog.close();
  });
}

const grid = document.querySelector("[data-catalog]");
if (grid) {
  const cards = [...grid.querySelectorAll("[data-card]")];
  const params = new URLSearchParams(location.search);
  const allowed = {
    type: ["tv", "movie", "ova", "ona", "special", "music"],
    status: ["announced", "ongoing", "completed", "paused", "cancelled"],
    age_rating: ["0+", "6+", "12+", "16+", "18+"],
    sort: ["trending", "popularity", "rating", "date", "year", "title"]
  };
  const error = document.getElementById("filter-error");
  const empty = document.getElementById("filter-empty");
  const server = document.getElementById("filter-server");
  let invalid = false;
  let invalidReason = "";
  Object.entries(allowed).forEach(([key, values]) => {
    const value = params.get(key);
    if (value && !values.includes(value)) invalid = true;
  });
  const knownGenres = ["detective", "slice", "adventure", "sports", "thriller", "drama", "fantasy", "mystery", "scifi", "comedy", "horror", "music", "romance", "mecha"];
  const knownStudios = ["a-1", "bones", "kyoani", "mappa", "madhouse", "wit", "saru", "ufotable", "gainax", "sunrise"];
  params.getAll("genre").forEach((genre) => {
    if (!knownGenres.includes(genre)) invalid = true;
  });
  const studioParam = params.get("studio");
  if (studioParam && !knownStudios.includes(studioParam)) invalid = true;
  const list = params.get("list");
  if (list && list !== "trend") invalid = true;
  const yearFrom = params.get("year_from");
  const yearTo = params.get("year_to");
  const yearOk = (value) => value == null || value === "" || (/^\d{4}$/.test(value) && Number(value) >= 1917 && Number(value) <= 2035);
  if (!yearOk(yearFrom) || !yearOk(yearTo)) {
    invalid = true;
    invalidReason = "Год в фильтре задан неверно.";
  } else if (yearFrom && yearTo && Number(yearFrom) > Number(yearTo)) {
    invalid = true;
    invalidReason = "Начальный год не может быть больше конечного.";
  }
  const scoreRaw = params.get("score_gte");
  if (scoreRaw != null && scoreRaw !== "") {
    const scoreNum = Number(scoreRaw);
    if (!/^\d+(\.\d+)?$/.test(scoreRaw) || scoreNum < 0 || scoreNum > 10) invalid = true;
  }
  const form = document.getElementById("filters");
  if (form) {
    form.querySelectorAll("input, select").forEach((el) => {
      const value = params.get(el.name);
      if (!value) return;
      if (el.type === "checkbox") el.checked = params.getAll(el.name).includes(el.value);
      else el.value = value;
    });
  }
  if (params.get("type")) document.body.dataset.type = params.get("type");
  const perPage = 6;
  let expanded = false;
  function titlesLabel(count) {
    const n10 = count % 10;
    const n100 = count % 100;
    const word = n10 === 1 && n100 !== 11 ? "тайтл" : n10 >= 2 && n10 <= 4 && (n100 < 12 || n100 > 14) ? "тайтла" : "тайтлов";
    return count + " " + word;
  }
  function match(card) {
    const type = params.get("type");
    const status = params.get("status");
    const age = params.get("age_rating");
    const studio = params.get("studio");
    const from = Number(params.get("year_from") || 0);
    const to = Number(params.get("year_to") || 0);
    const score = Number(params.get("score_gte") || 0);
    const genres = params.getAll("genre");
    if (type && card.dataset.type !== type) return false;
    if (status && card.dataset.status !== status) return false;
    if (age && card.dataset.age !== age) return false;
    if (studio && card.dataset.studio !== studio) return false;
    const year = Number(card.dataset.year);
    if (from && year < from) return false;
    if (to && year > to) return false;
    if (score && Number(card.dataset.score) < score) return false;
    if (genres.length && !genres.every((genre) => card.dataset.genres.split(" ").includes(genre))) return false;
    if (list === "trend" && card.dataset.list !== "trend") return false;
    if (hideAdult() && card.dataset.age === "18+") return false;
    return true;
  }
  if (list === "trend") {
    const heading = document.querySelector("main h1");
    if (heading) heading.textContent = "В тренде";
    const lead = document.querySelector("main .lead");
    if (lead) lead.textContent = "Все аниме из блока «В тренде» на главной.";
    document.title = "В тренде — Hentaiplus";
    if (form && !form.querySelector("[name=list]")) {
      const hidden = document.createElement("input");
      hidden.type = "hidden";
      hidden.name = "list";
      hidden.value = "trend";
      form.append(hidden);
    }
  }
  function apply() {
    const count = document.getElementById("result-count");
    const pager = document.getElementById("pager");
    if (invalid || params.get("demo") === "error") {
      if (error) {
        error.hidden = !invalid;
        if (invalid) error.textContent = invalidReason || "Неизвестный параметр фильтра. Запрос отклонён.";
      }
      if (server) server.hidden = params.get("demo") !== "error";
      grid.hidden = true;
      if (empty) empty.hidden = true;
      if (count) count.hidden = true;
      if (pager) pager.hidden = true;
      return;
    }
    if (error) error.hidden = true;
    if (server) server.hidden = true;
    grid.hidden = false;
    let list = cards.filter(match);
    const sort = params.get("sort") || "popularity";
    const byScore = (a, b) => Number(b.dataset.trend) - Number(a.dataset.trend)
      || a.dataset.name.localeCompare(b.dataset.name, "ru");
    const by = {
      trending: (a, b) => Number(b.dataset.list === "trend") - Number(a.dataset.list === "trend") || byScore(a, b),
      popularity: byScore,
      rating: (a, b) => Number(b.dataset.score) - Number(a.dataset.score),
      date: (a, b) => Number(b.dataset.added) - Number(a.dataset.added),
      year: (a, b) => Number(b.dataset.year) - Number(a.dataset.year),
      title: (a, b) => a.dataset.name.localeCompare(b.dataset.name, "ru")
    };
    list.sort(by[sort] || by.popularity);
    list.forEach((card) => grid.append(card));
    const rawPage = Number(params.get("page") || 1);
    const requested = Number.isInteger(rawPage) && rawPage > 0 ? rawPage : 1;
    const pages = Math.max(1, Math.ceil(list.length / perPage));
    const current = Math.min(requested, pages);
    const visible = expanded ? list : list.slice((current - 1) * perPage, current * perPage);
    cards.forEach((card) => { card.hidden = true; });
    visible.forEach((card) => { card.hidden = false; });
    armAdultCards();
    if (empty) empty.hidden = list.length !== 0;
    if (count) {
      count.hidden = false;
      count.textContent = titlesLabel(list.length);
    }
    if (!pager) return;
    pager.replaceChildren();
    pager.hidden = list.length <= perPage;
    if (pager.hidden) return;
    for (let i = 1; i <= pages; i++) {
      const link = document.createElement("a");
      const next = new URLSearchParams(params);
      next.set("page", String(i));
      next.delete("demo");
      link.href = "catalog.html?" + next.toString();
      link.textContent = String(i);
      if (!expanded && i === current) link.setAttribute("aria-current", "page");
      pager.append(link);
    }
    if (!expanded && current * perPage < list.length) {
      const more = document.createElement("button");
      more.className = "textbtn";
      more.type = "button";
      more.textContent = "Показать ещё";
      more.addEventListener("click", () => { expanded = true; apply(); });
      pager.append(more);
    }
  }
  apply();
  const retry = document.getElementById("retry");
  if (retry) retry.addEventListener("click", () => { params.delete("demo"); location.search = params.toString(); });
}

function animePageHref(item) {
  if (item && item.slug) return "title.html?slug=" + encodeURIComponent(item.slug);
  return "";
}

const searchRoot = document.querySelector("[data-search]");
if (searchRoot && typeof DEMO !== "undefined") {
  const params = new URLSearchParams(location.search);
  const q = (params.get("q") || "").trim().toLowerCase();
  const input = document.querySelector(".search input");
  if (input && q) input.value = q;
  const box = document.getElementById("search-results");
  const empty = document.getElementById("search-empty");
  if (q.length < 2) {
    empty.hidden = false;
    empty.textContent = "Введите хотя бы 2 символа.";
  } else {
    const titles = DEMO.titles.filter((item) => {
      if (hideAdult() && item.age === "18+") return false;
      const hay = [item.name, item.studio, item.type, item.typeRu, item.statusRu, ...(item.aliases || [])].join("\n").toLowerCase();
      if (hay.includes(q)) return true;
      return (item.genres || "").split(" ").some((slug) => {
        const genre = DEMO.genres.find((entry) => entry.slug === slug);
        return genre && (genre.name.toLowerCase().includes(q) || genre.slug.includes(q));
      });
    });
    const posts = DEMO.posts.filter((item) => item.title.toLowerCase().includes(q));
    const items = [...titles, ...posts];
    box.replaceChildren(...items.map((item) => {
      const li = document.createElement("li");
      const href = item.url || animePageHref(item);
      const link = document.createElement(href ? "a" : "span");
      if (href) link.href = href;
      if (item.age === "18+") link.dataset.age = "18+";
      link.textContent = item.name || item.title;
      const meta = document.createElement("span");
      meta.className = "muted";
      meta.textContent = " " + (item.year ? item.year + " · " + item.statusRu : item.meta);
      li.append(link, meta);
      return li;
    }));
    empty.hidden = items.length !== 0;
    if (!items.length) empty.textContent = "Ничего не найдено.";
    paintReleaseStatus(box);
  }
}

const genreRoot = document.querySelector("[data-genre-page]");
if (genreRoot && typeof DEMO !== "undefined") {
  const slug = new URLSearchParams(location.search).get("slug") || "comedy";
  const genre = DEMO.genres.find((item) => item.slug === slug);
  const heading = document.getElementById("genre-heading");
  const crumb = document.getElementById("genre-crumb");
  if (!genre) {
    if (heading) heading.textContent = "Жанр не найден";
    if (crumb) crumb.textContent = "Жанр";
    genreRoot.querySelectorAll("[data-card]").forEach((card) => { card.hidden = true; });
    const missing = document.getElementById("genre-empty");
    if (missing) {
      missing.hidden = false;
      missing.textContent = "Такого жанра нет.";
    }
    const text = document.getElementById("genre-text");
    if (text) text.hidden = true;
  } else {
    if (heading) heading.textContent = genre.name;
    if (crumb) crumb.textContent = genre.name;
    const cards = [...genreRoot.querySelectorAll("[data-card]")];
    const found = cards.filter((card) => card.dataset.genres.split(" ").includes(slug) && !(hideAdult() && card.dataset.age === "18+"));
    cards.forEach((card) => { card.hidden = !found.includes(card); });
    armAdultCards();
    const empty = document.getElementById("genre-empty");
    if (empty) empty.hidden = found.length !== 0;
    const text = document.getElementById("genre-text");
    if (text) text.textContent = genre.text;
  }
}

const yearRoot = document.querySelector("[data-year-page]");
if (yearRoot) {
  const year = new URLSearchParams(location.search).get("year") || "2025";
  const box = document.getElementById("year-box");
  const bad = document.getElementById("year-bad");
  const missing = document.getElementById("year-missing");
  if (!/^\d{4}$/.test(year) || Number(year) < 1917 || Number(year) > 2035) {
    bad.hidden = false;
    box.hidden = true;
    const heading = document.getElementById("year-heading");
    if (heading) heading.textContent = "Год указан неверно";
  } else {
    const cards = [...yearRoot.querySelectorAll("[data-card]")];
    const found = cards.filter((card) => card.dataset.year === year && !(hideAdult() && card.dataset.age === "18+"));
    cards.forEach((card) => { card.hidden = !found.includes(card); });
    armAdultCards();
    document.getElementById("year-heading").textContent = "Аниме " + year + " года";
    missing.hidden = found.length !== 0;
    const grid = yearRoot.querySelector(".home-grid");
    if (grid) grid.hidden = found.length === 0;
  }
}

const posterClass = {
  "ph-a": "loser",
  "ph-b": "ash",
  "ph-c": "draft",
  "ph-d": "night",
  "ph-e": "letters",
  "ph-f": "court",
  "ph-g": "house",
  "ph-h": "march",
  "ph-i": "frieren",
  "ph-j": "spy",
  "ph-k": "kimetsu",
  "ph-l": "evangelion",
  "ph-m": "violet",
  "ph-n": "bebop",
  "ph-o": "nagatoro"
};
if (typeof DEMO !== "undefined") {
  document.querySelectorAll(".card-art .ph, .poster .ph").forEach((node) => {
    const key = Object.keys(posterClass).find((name) => node.classList.contains(name));
    const item = key && DEMO.titles.find((title) => title.slug === posterClass[key]);
    if (!item || !item.poster) return;
    const img = document.createElement("img");
    img.src = safePoster(item);
    img.alt = "";
    img.dataset.slug = item.slug;
    node.replaceWith(img);
  });
}

const episodePage = document.querySelector("main[data-player]");
if (episodePage && typeof DEMO !== "undefined") {
  const episodeParams = new URLSearchParams(location.search);
  const episodeSlug = episodeParams.get("slug");
  const episodeNumber = episodeParams.get("episode");
  const episodeItem = episodeSlug && DEMO.titles.find((title) => title.slug === episodeSlug);
  const shownEpisode = /^[1-9]\d*$/.test(episodeNumber || "") ? episodeNumber : (episodeItem && episodeItem.episodes && episodeItem.episodes.length ? "1" : "");
  if (episodeItem && shownEpisode) {
    const crumbLink = episodePage.querySelector(".crumbs a");
    if (crumbLink) {
      crumbLink.textContent = episodeItem.name;
      crumbLink.href = episodeItem.href || ("title.html?slug=" + episodeItem.slug);
    }
    const crumbCurrent = episodePage.querySelector(".crumbs span:last-child");
    if (crumbCurrent) crumbCurrent.textContent = "Серия " + shownEpisode;
    const episodeHeading = episodePage.querySelector("h1");
    if (episodeHeading) episodeHeading.textContent = episodeItem.name + " · серия " + shownEpisode;
    document.title = episodeItem.name + " — серия " + shownEpisode + " — Hentaiplus";
  }
}

function avatarLetters(name) {
  const clean = String(name || "").replace(/^@/, "").trim();
  return [...clean].slice(0, 2).join("").toLocaleUpperCase("ru");
}
document.querySelectorAll(".avatar").forEach((node) => {
  if (node.querySelector("img") || node.textContent.trim()) return;
  let name = node.dataset.name;
  if (!name && node.classList.contains("lg")) {
    const heading = node.parentElement && node.parentElement.querySelector("h1");
    if (heading) name = heading.textContent.trim();
  }
  if (!name) name = "Reader";
  node.textContent = avatarLetters(name);
  node.setAttribute("aria-hidden", "true");
});

const plainTitle = document.querySelector("[data-plain-title]");
if (plainTitle && typeof DEMO !== "undefined") {
  const statusSlug = {
    "Анонсировано": "announced",
    "Вышел": "completed",
    "Выходит": "ongoing",
    "Пауза": "paused"
  };
  const studioSlug = {
    "A-1 Pictures": "a-1",
    "Bones": "bones",
    "MAPPA": "mappa",
    "Wit Studio": "wit",
    "Science SARU": "saru",
    "Kyoto Animation": "kyoani",
    "Madhouse": "madhouse",
    "ufotable": "ufotable",
    "Gainax": "gainax",
    "Sunrise": "sunrise",
    "Telecom Animation Film": "telecom"
  };
  const slug = new URLSearchParams(location.search).get("slug");
  const item = slug
    ? DEMO.titles.find((title) => title.slug === slug)
    : DEMO.titles.find((title) => title.slug === "draft");
  const chip = (href, text) => {
    const node = document.createElement(href ? "a" : "span");
    node.className = "chip";
    if (href) node.href = href;
    node.textContent = text;
    return node;
  };
  const keepLabel = (row) => {
    [...row.children].forEach((child) => {
      if (!child.classList.contains("k")) child.remove();
    });
  };
  if (!item) {
    const name = document.getElementById("t-name");
    if (name) name.textContent = "Тайтл не найден";
    const crumb = document.getElementById("t-crumb");
    if (crumb) crumb.textContent = "Не найден";
    const missing = document.getElementById("t-missing");
    if (missing) {
      missing.hidden = false;
      missing.textContent = "В этом примере нет карточки с таким адресом. Проверьте адрес или вернитесь в каталог.";
    }
    const heroExtra = document.getElementById("t-hero-extra");
    if (heroExtra) heroExtra.hidden = true;
    const extra = document.getElementById("t-extra");
    if (extra) extra.hidden = true;
    const actions = document.getElementById("t-actions");
    if (actions) actions.hidden = true;
    const posterCol = document.querySelector(".poster-col");
    if (posterCol) posterCol.hidden = true;
    document.title = "Тайтл не найден — Hentaiplus";
  }
  if (item) {
    document.getElementById("t-name").textContent = item.name;
    const crumb = document.getElementById("t-crumb");
    if (crumb) crumb.textContent = item.name;
    document.title = item.name + " — Hentaiplus";
    const aliases = document.getElementById("t-aliases");
    const aliasList = document.getElementById("t-alias-list");
    if (aliases && aliasList) {
      aliasList.textContent = (item.aliases || []).join(", ");
      aliases.hidden = !aliasList.textContent;
    }
    const rateLabel = document.getElementById("t-rate-label");
    const star = document.getElementById("t-star");
    const score = document.getElementById("t-score");
    const votes = document.getElementById("t-votes");
    if (item.score) {
      const shown = String(item.score);
      if (rateLabel) rateLabel.textContent = shown;
      if (star) star.className = "rate-star " + ratingStarClass(Number(item.score));
      if (score) score.textContent = shown;
      if (votes) votes.textContent = item.votes ? "(" + item.votes + ")" : "";
    } else {
      if (rateLabel) rateLabel.textContent = "Нет оценок";
      if (star) star.className = "rate-star star-none";
      if (score) score.textContent = "—";
      if (votes) votes.textContent = "(0)";
    }
    const commentsLabel = document.getElementById("t-comments-label");
    if (commentsLabel) commentsLabel.textContent = item.slug === "ash" ? "Комментарии" : "Нет комментариев";
    const chips = document.getElementById("t-chips");
    if (chips) {
      chips.replaceChildren(
        chip("catalog.html?type=" + encodeURIComponent(item.type), item.typeRu),
        chip(statusSlug[item.statusRu] ? "catalog.html?status=" + statusSlug[item.statusRu] : "", item.statusRu),
        chip("year.html?year=" + item.year, String(item.year))
      );
      const count = item.episodeCount || (item.episodes && item.episodes.length);
      if (count) chips.append(chip("", "Эпизоды: " + count));
    }
    const studios = document.getElementById("t-studios");
    if (studios) {
      keepLabel(studios);
      String(item.studio || "").split(",").map((part) => part.trim()).filter(Boolean).forEach((name) => {
        const key = studioSlug[name];
        studios.append(chip(key ? "catalog.html?studio=" + key : "", name));
      });
    }
    const genres = document.getElementById("t-genres");
    if (genres) {
      keepLabel(genres);
      String(item.genres || "").split(" ").filter(Boolean).forEach((key) => {
        const genre = DEMO.genres.find((entry) => entry.slug === key);
        genres.append(chip("genre.html?slug=" + encodeURIComponent(key), genre ? genre.name : key));
      });
    }
    const quality = document.getElementById("t-quality");
    const qualityValue = document.getElementById("t-quality-value");
    if (quality && qualityValue) {
      quality.hidden = !item.quality;
      qualityValue.textContent = item.quality || "";
    }
    const poster = document.getElementById("t-poster");
    const cover = document.getElementById("t-cover");
    [poster, cover].forEach((img) => {
      if (!img || !item.poster) return;
      img.dataset.slug = item.slug;
      img.src = item.poster;
    });
    const age = document.getElementById("t-age");
    if (age) age.textContent = item.age;
    const about = document.getElementById("t-text");
    if (about) about.textContent = item.text || "Серии на этой странице не опубликованы.";
    const views = document.getElementById("t-views");
    if (views) {
      views.hidden = !item.views;
      views.textContent = item.views ? "Уникальные просмотры: " + item.views : "";
    }
    const like = document.getElementById("t-like");
    const dislike = document.getElementById("t-dislike");
    const likeCount = item.likes || 0;
    const dislikeCount = item.dislikes || 0;
    if (like) {
      like.textContent = String(likeCount);
      like.parentElement.setAttribute("aria-label", "Нравится, " + likeCount);
    }
    if (dislike) {
      dislike.textContent = String(dislikeCount);
      dislike.parentElement.setAttribute("aria-label", "Не нравится, " + dislikeCount);
    }
    const episodes = document.getElementById("t-episodes");
    if (episodes) {
      episodes.replaceChildren();
      const list = item.episodes || [];
      if (!list.length) {
        const note = document.createElement("p");
        note.className = "prose";
        note.textContent = item.episodeCount
          ? "Запланировано " + item.episodeCount + " серий. Пока ни одна не опубликована, поэтому плеер не открывается."
          : "Серии на этой странице не опубликованы.";
        episodes.append(note);
      } else {
        const ol = document.createElement("ol");
        list.forEach((ep) => {
          const li = document.createElement("li");
          if (ep.note) {
            li.textContent = "Серия " + ep.number + ". " + ep.title + " — " + ep.note;
          } else {
            const link = document.createElement("a");
            if (ep.href) link.href = ep.href;
            else {
              const query = new URLSearchParams();
              query.set("slug", item.slug);
              query.set("episode", String(ep.number));
              link.href = "episode.html?" + query.toString();
            }
            link.textContent = "Серия " + ep.number + ". " + ep.title;
            li.append(link);
          }
          ol.append(li);
        });
        episodes.append(ol);
      }
    }
    const related = document.getElementById("t-related");
    const relatedList = document.getElementById("t-related-list");
    if (related && relatedList) {
      const others = DEMO.titles.filter((title) => title.slug !== item.slug && !title.draft).slice(0, 2);
      related.hidden = others.length === 0;
      relatedList.replaceChildren(...others.map((title) => {
        const link = document.createElement("a");
        link.className = "card";
        link.href = animePageHref(title);
        link.dataset.card = "";
        link.dataset.name = title.name;
        link.dataset.age = title.age;
        const art = document.createElement("div");
        art.className = "card-art";
        const img = document.createElement("img");
        img.alt = "";
        img.dataset.slug = title.slug;
        img.src = title.poster || "";
        art.append(img);
        const titleName = document.createElement("p");
        titleName.className = "card-title";
        titleName.textContent = title.name;
        const meta = document.createElement("p");
        meta.className = "card-meta";
        meta.textContent = title.year + " · " + title.statusRu;
        link.append(art, titleName, meta);
        return link;
      }));
    }
    const thread = document.getElementById("t-comments-thread");
    const empty = document.getElementById("t-comments-empty");
    const frames = document.getElementById("t-frames");
    const ashPage = item.slug === "ash";
    if (thread) thread.hidden = !ashPage;
    if (empty) empty.hidden = ashPage;
    if (frames) frames.hidden = !ashPage;
    paintReleaseStatus(plainTitle);
    paintAgeBadges(plainTitle);
    paintSafeImages();
  }
}

const player = document.querySelector("[data-player]");
if (player && document.getElementById("watch")) {
  const watch = document.getElementById("watch");
  const frame = document.getElementById("player-frame");
  const screen = document.getElementById("stage");
  const playCenter = document.getElementById("player-play");
  const toggle = document.getElementById("player-toggle");
  const mute = document.getElementById("player-mute");
  const seek = document.getElementById("player-seek");
  const time = document.getElementById("player-time");
  const skip = document.getElementById("skip-segment");
  const live = document.getElementById("player-live");
  const theater = document.getElementById("player-theater");
  const theaterText = theater.querySelector(".player-theater-label");
  const full = document.getElementById("player-full");
  const settings = document.getElementById("player-settings");
  const menu = document.getElementById("player-menu");
  const cc = document.getElementById("player-cc");
  const volume = document.getElementById("player-volume");
  const timeNow = document.getElementById("player-time-now");
  const timeEnd = document.getElementById("player-time-end");
  const playerNext = document.getElementById("player-next");
  const qualityBtn = document.getElementById("player-quality");
  const rateBtn = document.getElementById("player-rate");
  const audioBtn = document.getElementById("player-audio");
  const qualityValue = document.getElementById("player-quality-value");
  const rateValue = document.getElementById("player-rate-value");
  const audioValue = document.getElementById("player-audio-value");
  const prev = document.getElementById("ep-prev");
  const next = document.getElementById("ep-next");
  const episodeSelect = document.getElementById("ep-select");
  const video = document.getElementById("player-video");
  let duration = Number(watch.dataset.duration);
  let useVideo = false;
  const markers = {
    opening: { start: 0, end: Number(watch.dataset.openingEnd) },
    ending: { start: Number(watch.dataset.endingStart), end: Number(watch.dataset.endingEnd) }
  };
  const messages = {
    ready: "Серия готова",
    login: "Для этой серии нужен вход. Политика доступа: authenticated.",
    age: "Подтвердите возраст 16+, чтобы открыть серию.",
    processing: "Видео ещё обрабатывается: probing → transcoding.",
    unavailable: "Серия снята с выдачи: срок прав истёк.",
    error: "Не удалось воспроизвести поток. Можно повторить.",
    off: "Видео временно отключено. Поток не запрашивается.",
    region: "Недоступно в вашем регионе. Поток не запрашивается.",
    titleoff: "Видео отключено для этого тайтла. Поток не запрашивается."
  };
  let position = 0;
  let playing = false;
  let started = false;
  let ready = true;
  let last = 0;
  let idleTimer = 0;
  let level = 100;
  let muted = false;
  let playbackRate = 1;
  let qualityIndex = 0;
  let rateIndex = 0;
  let audioIndex = 0;
  const qualitySteps = ["1080p", "720p", "480p"];
  const rateSteps = [1, 1.25, 1.5];
  const rateKeys = ["rateNormal", "rate125", "rate15"];
  const audioKeys = ["audioRu", "audioOriginal"];
  const volHigh = '<path d="M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z"/>';
  const volLow = '<path d="M5 9v6h4l5 5V4L9 9H5zm11.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02z"/>';
  const volOff = '<path d="M16.5 12c0-1.77-1.02-3.29-2.5-4.03v2.21l2.45 2.45c.03-.2.05-.41.05-.63zm2.5 0c0 .94-.2 1.82-.54 2.64l1.51 1.51C20.63 14.91 21 13.5 21 12c0-4.28-2.99-7.86-7-8.77v2.06c2.89.86 5 3.54 5 6.71zM4.27 3 3 4.27 7.73 9H3v6h4l5 5v-6.73l4.25 4.25c-.67.52-1.42.93-2.25 1.18v2.06c1.38-.31 2.63-.95 3.69-1.81L19.73 21 21 19.73l-9-9L4.27 3zM12 4 9.91 6.09 12 8.18V4z"/>';

  function clock(ms) {
    const total = Math.max(0, Math.round(ms / 1000));
    const seconds = String(total % 60).padStart(2, "0");
    const minutes = Math.floor(total / 60) % 60;
    const hours = Math.floor(total / 3600);
    if (hours > 0) return hours + ":" + String(minutes).padStart(2, "0") + ":" + seconds;
    return minutes + ":" + seconds;
  }
  function segmentAt(ms) {
    if (ms >= markers.opening.start && ms < markers.opening.end) return "opening";
    if (ms >= markers.ending.start && ms < markers.ending.end) return "ending";
    return "";
  }
  function paintSkip() {
    const kind = ready && started ? segmentAt(position) : "";
    if (!kind) {
      skip.hidden = true;
      return;
    }
    const key = kind === "opening" ? "skipOpening" : "skipEnding";
    skip.hidden = false;
    skip.dataset.i18n = key;
    skip.textContent = dict[locale][key];
  }
  function paintTime() {
    timeNow.textContent = clock(position);
    timeEnd.textContent = clock(duration);
    const ratio = duration ? Math.min(100, Math.max(0, position / duration * 100)) : 0;
    seek.style.setProperty("--played", ratio + "%");
    if (document.activeElement !== seek) seek.value = String(Math.round(position));
  }
  function paintVolume() {
    const shown = muted ? 0 : level;
    volume.dataset.painting = "1";
    volume.value = String(shown);
    delete volume.dataset.painting;
    volume.style.setProperty("--vol", shown + "%");
    volume.setAttribute("aria-label", dict[locale].volume);
    volume.setAttribute("aria-valuetext", shown + "%");
    const silent = shown === 0;
    mute.setAttribute("aria-pressed", String(silent));
    mute.setAttribute("aria-label", dict[locale][silent ? "unmute" : "mute"]);
    const icon = mute.querySelector("svg");
    if (icon) icon.innerHTML = silent ? volOff : (shown < 50 ? volLow : volHigh);
    applyMedia();
  }
  function applyMedia() {
    if (!useVideo) return;
    video.playbackRate = playbackRate || 1;
    video.muted = muted || level === 0;
    video.volume = Math.min(1, Math.max(0, level / 100));
    const tracks = video.audioTracks;
    if (!tracks || tracks.length < 2) return;
    for (let i = 0; i < tracks.length; i += 1) tracks[i].enabled = i === audioIndex;
  }
  function paintMenu() {
    qualityValue.textContent = qualityIndex === 0 ? dict[locale].qualityAuto : qualitySteps[qualityIndex - 1];
    rateValue.textContent = dict[locale][rateKeys[rateIndex]];
    audioValue.textContent = dict[locale][audioKeys[audioIndex]];
  }
  function syncNext() {
    const disabled = next.getAttribute("aria-disabled") === "true";
    playerNext.setAttribute("aria-label", dict[locale].nextEpisode);
    playerNext.setAttribute("aria-disabled", String(disabled));
    if (disabled) {
      playerNext.removeAttribute("href");
      playerNext.tabIndex = -1;
    } else {
      playerNext.href = next.getAttribute("href") || "episode.html";
      playerNext.removeAttribute("tabindex");
    }
  }
  function paintFull() {
    const on = document.fullscreenElement === frame;
    full.setAttribute("aria-pressed", String(on));
    full.setAttribute("aria-label", dict[locale][on ? "exitFull" : "fullscreen"]);
    const icon = full.querySelector("svg");
    if (!icon) return;
    icon.innerHTML = on
      ? '<path d="M5 16h3v3h2v-5H5v2zm3-8H5v2h5V5H8v3zm6 11h2v-3h3v-2h-5v5zm2-11V5h-2v5h5V8h-3z"/>'
      : '<path d="M7 14H5v5h5v-2H7v-3zm-2-4h2V7h3V5H5v5zm12 7h-3v2h5v-5h-2v3zM14 5v2h3v3h2V5h-5z"/>';
  }
  function paintPlay() {
    const label = playing ? dict[locale].pause : dict[locale].play;
    toggle.setAttribute("aria-label", label);
    playCenter.hidden = !ready || playing;
    playCenter.setAttribute("aria-label", dict[locale].watch);
    frame.classList.toggle("is-playing", Boolean(playing && ready));
    toggle.innerHTML = playing
      ? '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M7 5h4v14H7zM13 5h4v14h-4z"/></svg>'
      : '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M8 5v14l11-7z"/></svg>';
  }
  function paintTheater() {
    const on = document.body.classList.contains("is-theater");
    const key = on ? "theaterOff" : "theaterOn";
    theater.setAttribute("aria-pressed", String(on));
    theater.setAttribute("aria-label", dict[locale][key]);
    theaterText.dataset.i18n = key;
    theaterText.textContent = dict[locale][key];
    const icon = theater.querySelector("svg");
    if (icon) icon.innerHTML = on
      ? '<path fill="currentColor" fill-rule="evenodd" d="M4 7h16v10H4V7zm1.5 1.5v7h13V8.5H5.5z"/>'
      : '<path fill="currentColor" fill-rule="evenodd" d="M3 6.25h12.2v11.5H3V6.25zm1.5 1.5v8.5h9.2v-8.5H4.5zM16.7 6.25H21v11.5h-4.3V6.25zm1.5 1.5v8.5H19.5v-8.5h-1.3z"/>';
    theater.title = dict[locale][key];
  }
  function setPosition(ms, keepPlaying) {
    position = Math.min(duration, Math.max(0, ms));
    if (position >= duration) playing = false;
    else if (keepPlaying != null) playing = keepPlaying;
    if (useVideo) {
      if (Math.abs(video.currentTime * 1000 - position) > 400) video.currentTime = position / 1000;
      if (playing) video.play().catch(() => { playing = false; paintPlay(); });
      else video.pause();
    }
    paintTime();
    paintPlay();
    paintSkip();
  }
  function armIdle() {
    clearTimeout(idleTimer);
    frame.classList.remove("is-idle");
    if (!playing || !menu.hidden || frame.contains(document.activeElement)) return;
    idleTimer = setTimeout(() => {
      if (playing && menu.hidden && !frame.contains(document.activeElement)) frame.classList.add("is-idle");
    }, 2500);
  }
  function loop(now) {
    if (useVideo) return;
    if (playing && ready) {
      const speed = playbackRate || 1;
      const elapsed = Math.min(100, Math.max(0, now - last));
      position = Math.min(duration, position + elapsed * 30 * speed);
      last = now;
      if (position >= duration) playing = false;
      paintTime();
      paintPlay();
      paintSkip();
    } else last = now;
    if (playing) requestAnimationFrame(loop);
  }
  function play() {
    if (!ready || playing) return;
    if (position >= duration) {
      position = 0;
      if (useVideo) video.currentTime = 0;
    }
    started = true;
    playing = true;
    applyMedia();
    if (useVideo) video.play().catch(() => { playing = false; paintPlay(); });
    else {
      last = performance.now();
      requestAnimationFrame(loop);
    }
    paintPlay();
    paintSkip();
    armIdle();
  }
  function pause() {
    playing = false;
    frame.classList.remove("is-idle");
    if (useVideo) video.pause();
    paintPlay();
  }
  function show(state) {
    ready = state === "ready";
    screen.textContent = ready ? "" : (messages[state] || messages.ready);
    screen.classList.toggle("is-quiet", ready);
    frame.classList.toggle("is-blocked", !ready);
    if (!ready) pause();
    playCenter.hidden = !ready || playing;
    player.querySelectorAll("[data-state]").forEach((button) => {
      button.setAttribute("aria-pressed", String(button.dataset.state === state));
    });
    paintSkip();
  }
  const params = new URLSearchParams(location.search);
  const slug = params.get("slug");
  const current = /^[1-9]\d*$/.test(params.get("episode") || "") ? Number(params.get("episode")) : 1;
  const pageTitle = typeof DEMO !== "undefined" && slug ? DEMO.titles.find((title) => title.slug === slug) : null;
  const pageEpisodes = pageTitle && Array.isArray(pageTitle.episodes) ? pageTitle.episodes : null;
  const episodeMax = pageEpisodes && pageEpisodes.length ? Math.max(...pageEpisodes.map((ep) => Number(ep.number))) : 3;
  if (pageEpisodes && pageEpisodes.length) {
    episodeSelect.replaceChildren();
    pageEpisodes.forEach((ep) => {
      const option = document.createElement("option");
      option.value = String(ep.number);
      option.textContent = ep.number + ". " + ep.title;
      episodeSelect.appendChild(option);
    });
  }
  const fileEpisode = pageEpisodes && pageEpisodes.find((ep) => Number(ep.number) === current);
  let hasFile = false;
  if (video && fileEpisode && fileEpisode.file) {
    hasFile = true;
    video.src = fileEpisode.file;
    const note = document.getElementById("player-note");
    if (note) note.textContent = "Сезон 2, серия 1. Опенинг 0:00–1:30, эндинг 22:00–23:30. Следующая серия сама не открывается.";
  }
  function episodeHref(number) {
    const nextParams = new URLSearchParams();
    if (slug) nextParams.set("slug", slug);
    if (number > 1) nextParams.set("episode", String(number));
    const query = nextParams.toString();
    return "episode.html" + (query ? "?" + query : "");
  }
  if ([...episodeSelect.options].some((option) => option.value === String(current))) episodeSelect.value = String(current);
  episodeSelect.addEventListener("change", () => { location.href = episodeHref(Number(episodeSelect.value)); });
  if (current <= 1) {
    prev.removeAttribute("href");
    prev.setAttribute("aria-disabled", "true");
  } else prev.href = episodeHref(current - 1);
  next.href = episodeHref(Math.min(episodeMax, current + 1));
  if (current >= episodeMax) {
    next.removeAttribute("href");
    next.setAttribute("aria-disabled", "true");
  }
  syncNext();
  if (!document.fullscreenEnabled) full.hidden = true;
  if (typeof window.matchMedia === "function") {
    const narrow = window.matchMedia("(max-width: 767px)");
    const placeTheater = () => {
      if (narrow.matches) menu.insertBefore(theater, menu.firstChild);
      else toggle.parentElement.insertBefore(theater, full);
    };
    placeTheater();
    if (typeof narrow.addEventListener === "function") narrow.addEventListener("change", placeTheater);
  }
  playCenter.addEventListener("click", play);
  toggle.addEventListener("click", () => { if (playing) pause(); else play(); });
  frame.addEventListener("click", (event) => {
    if (event.target.closest("button, a, input, label, .player-controls, .skip-segment, .player-menu")) return;
    if (playing) pause();
    else play();
  });
  seek.addEventListener("input", () => {
    if (!ready || !started) {
      seek.value = String(Math.round(position));
      return;
    }
    setPosition(Number(seek.value), playing);
    armIdle();
  });
  skip.addEventListener("click", () => {
    const kind = segmentAt(position);
    if (!kind || !started) return;
    const wasPlaying = playing;
    setPosition(markers[kind].end, wasPlaying);
    live.textContent = dict[locale][kind === "opening" ? "skippedOpening" : "skippedEnding"];
  });
  mute.addEventListener("click", () => {
    if (muted || level === 0) {
      muted = false;
      if (level === 0) level = 100;
    } else muted = true;
    paintVolume();
  });
  volume.addEventListener("input", () => {
    if (volume.dataset.painting === "1") return;
    level = Number(volume.value);
    muted = level === 0;
    paintVolume();
  });
  cc.addEventListener("click", () => cc.setAttribute("aria-pressed", String(cc.getAttribute("aria-pressed") !== "true")));
  settings.addEventListener("click", () => {
    const open = menu.hidden;
    menu.hidden = !open;
    settings.setAttribute("aria-expanded", String(open));
    if (open) menu.querySelector(".player-menu-row").focus();
    armIdle();
  });
  qualityBtn.addEventListener("click", () => {
    qualityIndex = (qualityIndex + 1) % (qualitySteps.length + 1);
    paintMenu();
  });
  rateBtn.addEventListener("click", () => {
    rateIndex = (rateIndex + 1) % rateSteps.length;
    playbackRate = rateSteps[rateIndex];
    applyMedia();
    paintMenu();
  });
  audioBtn.addEventListener("click", () => {
    audioIndex = (audioIndex + 1) % audioKeys.length;
    applyMedia();
    paintMenu();
  });
  function setTheater(on) {
    document.body.classList.toggle("is-theater", on);
    paintTheater();
  }
  theater.addEventListener("click", () => setTheater(!document.body.classList.contains("is-theater")));
  full.addEventListener("click", () => {
    if (!document.fullscreenEnabled) return;
    if (document.fullscreenElement) document.exitFullscreen();
    else frame.requestFullscreen();
  });
  frame.addEventListener("pointermove", armIdle);
  frame.addEventListener("focusin", () => { clearTimeout(idleTimer); frame.classList.remove("is-idle"); });
  frame.addEventListener("focusout", armIdle);
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || !player.contains(document.activeElement) && menu.hidden && !document.body.classList.contains("is-theater")) return;
    if (!menu.hidden) {
      menu.hidden = true;
      settings.setAttribute("aria-expanded", "false");
      settings.focus();
      event.preventDefault();
      return;
    }
    if (document.fullscreenElement) return;
    if (document.body.classList.contains("is-theater")) {
      setTheater(false);
      theater.focus();
      event.preventDefault();
    }
  });
  document.addEventListener("fullscreenchange", paintFull);
  window.refreshPlayerChrome = () => {
    paintPlay();
    paintTheater();
    paintSkip();
    paintVolume();
    paintMenu();
    paintFull();
    syncNext();
    cc.setAttribute("aria-label", dict[locale].captions);
    settings.setAttribute("aria-label", dict[locale].settings);
  };
  player.querySelectorAll("[data-state]").forEach((button) => {
    button.addEventListener("click", () => show(button.dataset.state));
  });
  if (video) {
    video.addEventListener("loadedmetadata", () => {
      if (!Number.isFinite(video.duration) || video.duration <= 0) return;
      useVideo = true;
      duration = Math.round(video.duration * 1000);
      seek.max = String(duration);
      applyMedia();
      paintTime();
    });
    video.addEventListener("timeupdate", () => {
      if (!useVideo) return;
      position = Math.min(duration, Math.round(video.currentTime * 1000));
      paintTime();
      paintSkip();
    });
    video.addEventListener("ended", () => {
      playing = false;
      position = duration;
      frame.classList.remove("is-idle");
      paintTime();
      paintPlay();
      paintSkip();
    });
    video.addEventListener("error", () => {
      if (!hasFile) return;
      useVideo = false;
      show("error");
    });
  }
  show("ready");
  paintTime();
  paintPlay();
  paintTheater();
  paintVolume();
  paintMenu();
  paintFull();
}

document.querySelectorAll("[data-comment-action]").forEach((button) => {
  button.addEventListener("click", () => {
    const item = button.closest("li");
    const panel = item.querySelector(':scope > [data-comment-panel="' + button.dataset.commentAction + '"]');
    if (!panel) return;
    const open = panel.hidden;
    item.querySelectorAll(":scope > [data-comment-panel]").forEach((el) => { el.hidden = true; });
    item.querySelectorAll(":scope > .comment-actions [data-comment-action]").forEach((el) => el.setAttribute("aria-expanded", "false"));
    panel.hidden = !open;
    button.setAttribute("aria-expanded", String(open));
    if (open) {
      if (button.dataset.commentAction === "reply") {
        const meta = item.querySelector(":scope > .comment-meta");
        const author = meta && meta.querySelector(":scope > a, :scope > span:not(.muted):not(.supporter):not(.reply-to)");
        const name = author ? author.textContent.trim() : "";
        const label = panel.querySelector("label");
        const text = label && [...label.childNodes].find((node) => node.nodeType === 3);
        if (text && name) text.nodeValue = "Ответ для " + name;
      }
      const field = panel.querySelector("textarea");
      if (field) field.focus();
    }
  });
});

const notes = document.querySelector("[data-notes]");
if (notes) {
  const read = document.getElementById("read-all");
  if (read) read.addEventListener("click", () => notes.querySelectorAll(".unread").forEach((item) => item.classList.remove("unread")));
}

const editor = document.querySelector("[data-editor]");
if (editor) {
  let dirty = false;
  editor.addEventListener("input", () => { dirty = true; });
  window.addEventListener("beforeunload", (event) => {
    if (!dirty) return;
    event.preventDefault();
    event.returnValue = "";
  });
  editor.addEventListener("submit", () => { dirty = false; });
  const conflict = document.getElementById("show-conflict");
  if (conflict) conflict.addEventListener("click", () => { document.getElementById("conflict").hidden = false; });
}

const dialog = document.getElementById("lightbox");
if (dialog) {
  const openFrame = (source) => {
    const media = source.querySelector("svg, img");
    if (!media) return;
    const copy = media.cloneNode(true);
    copy.querySelectorAll("[id]").forEach((node) => node.removeAttribute("id"));
    document.getElementById("light-body").replaceChildren(copy);
    dialog.showModal();
  };
  const cover = document.getElementById("open-cover");
  if (cover) cover.addEventListener("click", () => openFrame(cover));
  document.querySelectorAll("[data-frame]").forEach((button) => {
    button.addEventListener("click", () => openFrame(button));
  });
  document.getElementById("light-close").addEventListener("click", () => dialog.close());
  dialog.addEventListener("click", (event) => { if (event.target === dialog) dialog.close(); });
}

const avatarFile = document.getElementById("avatar-file");
if (avatarFile) {
  avatarFile.addEventListener("change", () => {
    const status = document.getElementById("avatar-status");
    const file = avatarFile.files && avatarFile.files[0];
    if (!status) return;
    status.hidden = false;
    if (!file) return;
    const avatarTypes = ["image/jpeg", "image/png", "image/webp", "image/avif"];
    if (!avatarTypes.includes(file.type)) status.textContent = "Нужен JPEG, PNG, WebP или AVIF.";
    else if (file.size > 2 * 1024 * 1024) status.textContent = "Файл больше 2 МБ.";
    else status.textContent = "Пример: «" + file.name + "» выбран, на сервер не отправляется.";
  });
}

const imageTypes = ["image/jpeg", "image/png", "image/webp", "image/avif"];
function bindDrop(input) {
  const zone = input.closest(".drop");
  if (!zone) return;
  zone.addEventListener("dragover", (event) => event.preventDefault());
  zone.addEventListener("drop", (event) => {
    event.preventDefault();
    const files = event.dataTransfer && event.dataTransfer.files;
    if (!files || !files.length) return;
    const transfer = new DataTransfer();
    const list = input.multiple ? [...files] : [files[0]];
    list.forEach((file) => transfer.items.add(file));
    input.files = transfer.files;
    input.dispatchEvent(new Event("change"));
  });
}
const posterFile = document.getElementById("poster-file");
if (posterFile) {
  posterFile.addEventListener("change", async () => {
    const status = document.getElementById("poster-status");
    const preview = document.getElementById("poster-preview");
    const file = posterFile.files && posterFile.files[0];
    if (!status) return;
    status.hidden = false;
    if (preview) preview.hidden = true;
    if (!file) return;
    if (!imageTypes.includes(file.type)) {
      status.textContent = "Нужен JPEG, PNG, WebP или AVIF.";
      return;
    }
    if (file.size > 5 * 1024 * 1024) {
      status.textContent = "Файл больше 5 МБ.";
      return;
    }
    try {
      const bitmap = await createImageBitmap(file);
      const canvas = document.createElement("canvas");
      canvas.width = bitmap.width;
      canvas.height = bitmap.height;
      canvas.getContext("2d").drawImage(bitmap, 0, 0);
      bitmap.close();
      const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/webp", 0.9));
      if (!blob) throw new Error("webp");
      if (preview) {
        preview.src = URL.createObjectURL(blob);
        preview.alt = "Предпросмотр постера";
        preview.hidden = false;
      }
      status.textContent = "Пример: «" + file.name + "» преобразован в WebP, " + Math.max(1, Math.ceil(blob.size / 1024)) + " КБ. На сервер файл не уходит.";
    } catch (e) {
      status.textContent = "Файл выбран, но браузер не собрал WebP. На сервер он не уходит.";
    }
  });
  bindDrop(posterFile);
}

const coversFile = document.getElementById("covers-file");
if (coversFile) {
  coversFile.addEventListener("change", () => {
    const status = document.getElementById("covers-status");
    if (!status) return;
    const files = [...(coversFile.files || [])];
    status.hidden = false;
    if (!files.length) return;
    if (files.length > 5) {
      status.textContent = "Можно выбрать не больше 5 обложек.";
      return;
    }
    const bad = files.find((file) => !imageTypes.includes(file.type) || file.size > 5 * 1024 * 1024);
    status.textContent = bad
      ? "Каждая обложка — JPEG, PNG, WebP или AVIF до 5 МБ."
      : "Пример: выбрано " + files.length + ". На сервер файлы не уходят.";
  });
  bindDrop(coversFile);
}

document.querySelectorAll("[data-session]").forEach((button) => {
  button.addEventListener("click", () => {
    const status = document.getElementById("session-status");
    if (!status) return;
    status.hidden = false;
    status.textContent = button.dataset.session === "others"
      ? "В примере остальные сессии не завершаются."
      : "В примере эта сессия не завершается.";
  });
});

const payNote = document.getElementById("pay-note");
if (payNote) {
  const amount = new URLSearchParams(location.search).get("amount");
  if (["100", "300", "500", "1000"].includes(amount)) {
    const lead = document.createElement("p");
    lead.textContent = "В форме была сумма " + amount + " ₽.";
    payNote.before(lead);
  }
}

const relationForm = document.getElementById("relation-form");
if (relationForm && typeof DEMO !== "undefined") {
  const queryInput = document.getElementById("relation-q");
  const idInput = document.getElementById("relation-id");
  const typeInput = document.getElementById("relation-type");
  const list = document.getElementById("relation-list");
  const more = document.getElementById("relation-more");
  const state = document.getElementById("relation-state");
  const picked = document.getElementById("relation-picked");
  const pageSize = 4;
  let page = 1;
  let matches = [];
  let active = -1;
  let token = 0;
  let timer = 0;
  let lockId = false;

  const graphemeCount = (value) => {
    if (typeof Intl !== "undefined" && Intl.Segmenter) {
      return [...new Intl.Segmenter(undefined, { granularity: "grapheme" }).segment(value)].length;
    }
    return [...value].length;
  };
  const takenIds = () => new Set([...picked.querySelectorAll("[data-id]")].map((node) => node.dataset.id));
  const say = (text) => {
    state.hidden = !text;
    state.textContent = text || "";
  };
  const closeList = () => {
    list.hidden = true;
    list.replaceChildren();
    more.hidden = true;
    queryInput.setAttribute("aria-expanded", "false");
    queryInput.removeAttribute("aria-activedescendant");
    active = -1;
  };
  const paint = () => {
    const slice = matches.slice(0, page * pageSize);
    list.replaceChildren(...slice.map((item, index) => {
      const option = document.createElement("li");
      option.className = "combo-option";
      option.id = "relation-opt-" + item.id;
      option.setAttribute("role", "option");
      option.setAttribute("aria-selected", String(index === active));
      option.dataset.id = String(item.id);
      const img = document.createElement("img");
      img.src = item.poster;
      img.alt = "";
      const text = document.createElement("span");
      const name = document.createElement("strong");
      name.textContent = item.name;
      text.append(name);
      if (item.aliases && item.aliases[0]) {
        const alias = document.createElement("small");
        alias.textContent = item.aliases[0];
        text.append(alias);
      }
      const meta = document.createElement("small");
      const status = item.draft ? "Черновик · " + item.statusRu : item.statusRu;
      meta.textContent = [item.year, item.typeRu, status, "ID " + item.id].join(" · ");
      paintReleaseStatus(meta);
      text.append(meta);
      option.append(img, text);
      return option;
    }));
    list.hidden = slice.length === 0;
    queryInput.setAttribute("aria-expanded", String(slice.length > 0));
    more.hidden = matches.length <= slice.length;
    const current = list.querySelector('[aria-selected="true"]');
    if (current) {
      queryInput.setAttribute("aria-activedescendant", current.id);
      current.scrollIntoView({ block: "nearest" });
    } else queryInput.removeAttribute("aria-activedescendant");
  };
  const choose = (item) => {
    lockId = true;
    idInput.value = String(item.id);
    queryInput.value = item.name;
    lockId = false;
    closeList();
    say("");
  };
  const lookup = (raw) => {
    const query = raw.trim();
    const taken = takenIds();
    taken.add(String(relationForm.dataset.excludeId || ""));
    const pool = DEMO.titles.filter((item) => !taken.has(String(item.id)));
    if (!query) return { kind: "idle" };
    const exact = DEMO.titles.find((item) => String(item.id) === query);
    if (graphemeCount(query) < 2) {
      if (exact && taken.has(String(exact.id))) return { kind: "taken" };
      return exact && pool.includes(exact) ? { kind: "ok", items: [exact] } : { kind: "short" };
    }
    const needle = query.toLowerCase();
    const items = pool.filter((item) => {
      const fields = [item.name, ...(item.aliases || []), item.year, item.type, item.typeRu, item.statusRu, item.studio, item.id];
      return fields.some((field) => String(field).toLowerCase().includes(needle));
    });
    return { kind: "ok", items };
  };
  const run = () => {
    const current = ++token;
    const query = queryInput.value;
    say(query.trim() ? "Ищем…" : "");
    queryInput.setAttribute("aria-busy", "true");
    timer = window.setTimeout(() => {
      if (current !== token) return;
      queryInput.removeAttribute("aria-busy");
      let result;
      try {
        result = lookup(query);
      } catch (e) {
        result = { kind: "error" };
      }
      page = 1;
      active = -1;
      matches = [];
      if (result.kind === "idle") {
        closeList();
        say("");
        return;
      }
      if (result.kind === "short") {
        closeList();
        say("Введите хотя бы 2 символа или точный ID.");
        return;
      }
      if (result.kind === "taken") {
        closeList();
        say("Этот тайтл уже в списке или это текущая карточка.");
        return;
      }
      if (result.kind === "error") {
        closeList();
        say("Поиск сейчас недоступен.");
        return;
      }
      matches = result.items;
      if (!matches.length) {
        closeList();
        say("Ничего не найдено.");
        return;
      }
      say(matches.length > pageSize ? "Найдено " + matches.length + ". Показана первая порция." : "");
      paint();
    }, 180);
  };

  queryInput.addEventListener("input", () => {
    if (!lockId) idInput.value = "";
    const status = relationForm.querySelector(".form-status");
    if (status) status.hidden = true;
    window.clearTimeout(timer);
    run();
  });
  queryInput.addEventListener("keydown", (event) => {
    const options = [...list.querySelectorAll("[role=option]")];
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (!options.length) return;
      if (event.key === "ArrowDown") active = active + 1 >= options.length ? 0 : active + 1;
      else active = active - 1 < 0 ? options.length - 1 : active - 1;
      paint();
    } else if (event.key === "Enter" && !list.hidden && options.length) {
      event.preventDefault();
      const item = matches.find((entry) => String(entry.id) === options[Math.max(active, 0)].dataset.id);
      if (item) choose(item);
    } else if (event.key === "Escape") {
      closeList();
    }
  });
  list.addEventListener("mousedown", (event) => event.preventDefault());
  list.addEventListener("click", (event) => {
    const option = event.target.closest("[role=option]");
    if (!option) return;
    const item = matches.find((entry) => String(entry.id) === option.dataset.id);
    if (item) choose(item);
  });
  more.addEventListener("click", () => {
    page += 1;
    active = Math.min(active, page * pageSize - 1);
    paint();
    say("");
  });
  document.addEventListener("click", (event) => {
    if (!relationForm.contains(event.target)) closeList();
  });
  picked.addEventListener("click", (event) => {
    const button = event.target.closest("[data-remove-relation]");
    if (!button) return;
    button.closest("li").remove();
  });
  relationForm.addEventListener("submit", () => {
    const id = idInput.value.trim();
    const item = DEMO.titles.find((entry) => String(entry.id) === id);
    const taken = takenIds();
    const status = relationForm.querySelector(".form-status");
    let message = relationForm.dataset.message;
    if (!item || String(item.id) === String(relationForm.dataset.excludeId)) message = "Выберите существующий тайтл. Текущую карточку связать с собой нельзя.";
    else if (taken.has(id)) message = "Этот тайтл уже есть в списке.";
    else {
      const row = document.createElement("li");
      row.dataset.id = id;
      const text = document.createElement("span");
      const href = animePageHref(item);
      const link = document.createElement(href ? "a" : "span");
      if (href) link.href = href;
      link.textContent = item.name;
      const meta = document.createElement("small");
      meta.className = "muted";
      meta.textContent = typeInput.selectedOptions[0].textContent + " · ID " + id;
      text.append(link, meta);
      const remove = document.createElement("button");
      remove.className = "textbtn";
      remove.type = "button";
      remove.dataset.removeRelation = "";
      remove.textContent = "Удалить";
      row.append(text, remove);
      picked.append(row);
      queryInput.value = "";
      idInput.value = "";
      closeList();
      message = "В примере связь видна только на этой странице и на сервер не уходит.";
    }
    window.setTimeout(() => {
      status.hidden = false;
      status.textContent = message;
    }, 0);
  });
}

const emailSlot = document.getElementById("login-email");
if (emailSlot) {
  const value = new URLSearchParams(location.search).get("email");
  if (value) emailSlot.textContent = value;
  const editLink = document.querySelector(".email-box a");
  const returnTo = safeReturnTo();
  if (editLink && returnTo) {
    const target = new URL(editLink.getAttribute("href"), location.href);
    target.searchParams.set("return_to", returnTo);
    editLink.href = target.href;
  }
}

document.querySelectorAll("[data-demo-state]").forEach((button) => {
  button.addEventListener("click", () => {
    const box = document.getElementById(button.getAttribute("aria-controls"));
    if (!box) return;
    box.hidden = false;
    box.textContent = button.dataset.demoState;
  });
});

document.querySelectorAll("[data-react]").forEach((button) => {
  button.addEventListener("click", () => {
    const next = button.getAttribute("aria-pressed") !== "true";
    const group = button.parentElement;
    group.querySelectorAll("[data-react]").forEach((el) => el.setAttribute("aria-pressed", "false"));
    button.setAttribute("aria-pressed", String(next));
    const status = group.nextElementSibling;
    if (!status || !status.classList.contains("form-status")) return;
    status.hidden = false;
    status.textContent = next ? "В примере реакция не сохраняется." : "Реакция снята только на этой странице.";
  });
});

const unmute = document.querySelector("[data-unmute]");
if (unmute) {
  unmute.addEventListener("click", () => {
    const row = unmute.closest("li");
    if (row) row.hidden = true;
    const status = document.getElementById("mute-status");
    if (!status) return;
    status.hidden = false;
    status.textContent = "Кира снова видна в примере только на этой странице.";
  });
}

const passkey = document.querySelector("[data-passkey]");
if (passkey) {
  passkey.addEventListener("click", () => {
    const status = document.getElementById("passkey-status");
    if (!status) return;
    status.hidden = false;
    status.textContent = "Отзыв ключа в примере не выполняется.";
  });
}

document.querySelectorAll("[data-oauth-link]").forEach((button) => {
  button.addEventListener("click", () => {
    const status = document.getElementById("oauth-link-status");
    if (!status) return;
    status.hidden = false;
    status.textContent = "Связка с " + button.dataset.oauthLink + " в примере не меняется.";
  });
});

const tokenNote = document.getElementById("token-note");
if (tokenNote && new URLSearchParams(location.search).get("state") === "used") {
  tokenNote.textContent = "Ссылка уже использована, устарела или не подходит. Запросите новую. Экран не сообщает, существует ли адрес.";
  const tokenForm = tokenNote.parentElement.querySelector("form");
  if (tokenForm) tokenForm.hidden = true;
}

const postList = document.getElementById("post-list");
if (postList) {
  const params = new URLSearchParams(location.search);
  const year = params.get("year");
  const anime = params.get("anime");
  const page = params.get("page") || "1";
  const form = postList.previousElementSibling;
  if (form && form.matches("form")) {
    const yearField = form.querySelector("[name=year]");
    const animeField = form.querySelector("[name=anime]");
    if (yearField && year) yearField.value = year;
    if (animeField && anime) animeField.value = anime;
  }
  let shown = 0;
  postList.querySelectorAll("li").forEach((item) => {
    const okYear = !year || year === "all" || item.dataset.year === year;
    const okAnime = !anime || anime === "all" || item.dataset.anime === anime;
    const visible = page === "1" && okYear && okAnime;
    item.hidden = !visible;
    if (visible) shown += 1;
  });
  const empty = document.getElementById("post-empty");
  if (empty) empty.hidden = shown > 0;
  const pager = postList.parentElement.querySelector(".pager");
  if (pager) {
    pager.querySelectorAll("a").forEach((link) => {
      const linkPage = new URL(link.getAttribute("href"), location.href).searchParams.get("page") || "1";
      if (linkPage === page) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
    });
  }
}

const settingsNav = document.querySelector(".menu-col");
if (settingsNav && document.getElementById("email") && document.getElementById("profile")) {
  const markSettings = () => {
    const id = location.hash || "#profile";
    settingsNav.querySelectorAll("a[href^='#']").forEach((link) => {
      if (link.getAttribute("href") === id) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
    });
  };
  window.addEventListener("hashchange", markSettings);
  markSettings();
}

const siteSearch = document.querySelector("form.search");
const siteQuery = document.getElementById("q");
if (siteSearch && siteQuery && typeof DEMO !== "undefined") {
  const list = document.createElement("ul");
  list.id = "search-list";
  list.className = "search-list";
  list.setAttribute("role", "listbox");
  list.hidden = true;
  siteSearch.append(list);
  siteQuery.setAttribute("role", "combobox");
  siteQuery.setAttribute("aria-autocomplete", "list");
  siteQuery.setAttribute("aria-expanded", "false");
  siteQuery.setAttribute("aria-controls", "search-list");
  siteQuery.setAttribute("aria-keyshortcuts", "Control+K");
  let options = [];
  let active = -1;
  let armed = false;

  function graphemes(value) {
    if (typeof Intl !== "undefined" && Intl.Segmenter) {
      return [...new Intl.Segmenter(undefined, { granularity: "grapheme" }).segment(value)].length;
    }
    return [...value].length;
  }

  function closeSearch() {
    list.hidden = true;
    list.replaceChildren();
    siteQuery.setAttribute("aria-expanded", "false");
    siteQuery.removeAttribute("aria-activedescendant");
    options = [];
    active = -1;
    armed = false;
  }

  function paintSearch() {
    list.replaceChildren();
    options.forEach((entry, index) => {
      const item = document.createElement("li");
      item.setAttribute("role", "presentation");
      const href = animePageHref(entry);
      const link = document.createElement(href ? "a" : "span");
      if (!href) link.className = "search-hit";
      link.id = "search-opt-" + entry.id;
      if (href) link.href = href;
      link.setAttribute("role", "option");
      link.setAttribute("aria-selected", String(index === active));
      const image = document.createElement("img");
      image.dataset.slug = entry.slug || "";
      image.src = safePoster(entry);
      image.alt = "";
      if (entry.age === "18+") link.dataset.age = "18+";
      const text = document.createElement("span");
      text.textContent = entry.name;
      const meta = document.createElement("small");
      meta.textContent = (entry.draft ? "Черновик · " : "") + entry.year + " · " + entry.statusRu + " · " + entry.typeRu;
      paintReleaseStatus(meta);
      text.append(meta);
      link.append(image, text);
      item.append(link);
      list.append(item);
    });
    if (active >= 0 && options[active]) siteQuery.setAttribute("aria-activedescendant", "search-opt-" + options[active].id);
    else siteQuery.removeAttribute("aria-activedescendant");
  }

  function saySearch(message) {
    list.replaceChildren();
    const item = document.createElement("li");
    item.className = "search-note";
    item.textContent = message;
    list.append(item);
    list.hidden = false;
    siteQuery.setAttribute("aria-expanded", "true");
    options = [];
    active = -1;
    armed = false;
  }

  function runSearch() {
    const query = siteQuery.value.trim();
    if (graphemes(query) < 2) {
      if (!query) closeSearch();
      else saySearch(document.documentElement.lang === "en" ? "Type at least 2 characters." : "Введите хотя бы 2 символа.");
      return;
    }
    const needle = query.toLocaleLowerCase();
    const staff = document.body.dataset.auth === "user";
    armed = false;
    options = DEMO.titles.filter((entry) => {
      if (entry.draft && !staff) return false;
      if (hideAdult() && entry.age === "18+") return false;
      const hay = [entry.name, entry.type, entry.typeRu, entry.statusRu, String(entry.year), String(entry.id)].concat(entry.aliases || []);
      return hay.some((part) => String(part).toLocaleLowerCase().includes(needle));
    }).slice(0, 6);
    active = options.length ? 0 : -1;
    if (!options.length) {
      saySearch(document.documentElement.lang === "en" ? "Nothing found." : "Ничего не найдено.");
      return;
    }
    list.hidden = false;
    siteQuery.setAttribute("aria-expanded", "true");
    paintSearch();
  }

  siteQuery.addEventListener("input", runSearch);
  siteQuery.addEventListener("focus", runSearch);
  siteQuery.addEventListener("keydown", (event) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      if (!options.length) return;
      event.preventDefault();
      armed = true;
      active = event.key === "ArrowDown" ? (active + 1) % options.length : (active - 1 + options.length) % options.length;
      paintSearch();
    } else if (event.key === "Enter" && armed && options.length && active >= 0) {
      const entry = options[active];
      if (entry.age === "18+" && !ageConfirmed() && !hideAdult()) {
        event.preventDefault();
        openAgeGate({ confirm: releaseAdult });
        return;
      }
      const href = animePageHref(entry);
      if (!href) return;
      event.preventDefault();
      location.href = href;
    } else if (event.key === "Escape" && !list.hidden) {
      event.stopPropagation();
      closeSearch();
    }
  });
  list.addEventListener("mousedown", (event) => event.preventDefault());
  document.addEventListener("click", (event) => {
    if (!siteSearch.contains(event.target)) closeSearch();
  });
}

function ageBag() {
  try {
    const data = JSON.parse(window.name || "{}");
    return data && typeof data === "object" ? data : {};
  } catch (e) { return {}; }
}
function writeAgeBag(patch) {
  try { window.name = JSON.stringify(Object.assign(ageBag(), patch)); } catch (e) {}
}
function ageConfirmed() {
  let until = 0;
  try { until = Number(sessionStorage.getItem("anime-age-until") || 0); } catch (e) {}
  if (!until) until = Number(ageBag().ageUntil || 0);
  return until > Date.now();
}
function hideAdult() {
  try {
    const local = localStorage.getItem("anime-hide-adult");
    if (local === "1" || local === "0") return local === "1";
  } catch (e) {}
  return ageBag().hideAdult === "1";
}
function safePoster(item) {
  if (!item) return "";
  if (item.age === "18+" && item.posterBlur && (hideAdult() || !ageConfirmed())) return item.posterBlur;
  return item.poster || "";
}
function paintSafeImages() {
  if (typeof DEMO === "undefined") return;
  document.querySelectorAll("img[data-slug]").forEach((img) => {
    const item = DEMO.titles.find((title) => title.slug === img.dataset.slug);
    if (!item) return;
    const next = safePoster(item);
    if (next && img.getAttribute("src") !== next) img.src = next;
  });
}
function applyAdultCollections() {
  const page = location.pathname.split("/").pop();
  const personal = page === "bookmarks.html" || page === "history.html" || page === "following.html";
  if (document.body.dataset.nav !== "home" && !personal) return;
  const block = hideAdult() || !ageConfirmed();
  document.querySelectorAll("[data-card][data-age='18+']").forEach((card) => { card.hidden = block; });
}
function armAdultCards() {
  const en = document.documentElement.lang === "en";
  document.querySelectorAll("[data-card][data-age='18+']").forEach((card) => {
    const locked = !card.hidden && !ageConfirmed() && !hideAdult();
    if (!locked) {
      card.removeAttribute("role");
      card.removeAttribute("tabindex");
      card.removeAttribute("aria-haspopup");
      card.removeAttribute("aria-label");
      return;
    }
    const name = card.dataset.name || (en ? "Title" : "Тайтл");
    card.setAttribute("role", "button");
    card.tabIndex = 0;
    card.setAttribute("aria-haspopup", "dialog");
    card.setAttribute("aria-label", en
      ? name + ". Rated 18+, poster blurred. Confirm age"
      : name + ". Контент 18+, постер размыт. Подтвердить возраст");
  });
}
function paintGenreCovers() {
  if (typeof DEMO === "undefined") return;
  document.querySelectorAll(".genre-tile img[data-slug]").forEach((img) => {
    const item = DEMO.titles.find((title) => title.slug === img.dataset.slug);
    if (!item) return;
    if (hideAdult() && item.age === "18+") {
      const slug = new URL(img.closest("a").href).searchParams.get("slug");
      const fallback = { adventure: "frieren", fantasy: "frieren" }[slug];
      const next = fallback && DEMO.titles.find((title) => title.slug === fallback);
      if (next) {
        img.removeAttribute("data-slug");
        img.src = next.poster;
      } else img.remove();
      return;
    }
    const src = safePoster(item);
    if (src) img.src = src;
  });
}
function releaseAdult() {
  const until = String(Date.now() + 24 * 60 * 60 * 1000);
  try { sessionStorage.setItem("anime-age-until", until); } catch (e) {}
  writeAgeBag({ ageUntil: until });
  paintSafeImages();
  applyAdultCollections();
  armAdultCards();
}
function openAgeGate(options) {
  const hideOnly = !!(options && options.hideOnly);
  const en = document.documentElement.lang === "en";
  let dialog = document.getElementById("age-dialog");
  if (!dialog) {
    dialog = document.createElement("dialog");
    dialog.id = "age-dialog";
    dialog.tabIndex = -1;
    document.body.append(dialog);
  }
  dialog.replaceChildren();
  const title = document.createElement("h2");
  title.id = "age-dialog-title";
  title.textContent = hideOnly
    ? (en ? "Adult content is hidden" : "Взрослый контент скрыт")
    : (en ? "Rated 18+" : "Контент 18+");
  const text = document.createElement("p");
  text.textContent = hideOnly
    ? (en ? "The stricter filter is on. Confirming age does not turn it off." : "В настройках включено «Скрывать взрослый контент». Подтверждение возраста его не снимает.")
    : (en ? "The poster stays blurred until age is confirmed. Signing in does not confirm age." : "Постер заменён размытой версией, пока возраст не подтверждён. Вход в аккаунт возраст не подтверждает.");
  const actions = document.createElement("div");
  actions.className = "row-actions";
  let confirmBtn = null;
  if (!hideOnly) {
    confirmBtn = document.createElement("button");
    confirmBtn.type = "button";
    confirmBtn.className = "black";
    confirmBtn.textContent = en ? "Confirm age and continue" : "Подтвердить возраст и продолжить";
    actions.append(confirmBtn);
  }
  const back = document.createElement("button");
  back.type = "button";
  back.className = "textbtn";
  back.textContent = en ? "Go back" : "Вернуться";
  actions.append(back);
  dialog.setAttribute("aria-labelledby", "age-dialog-title");
  dialog.append(title, text, actions);
  let done = false;
  const finish = (ok) => {
    if (done) return;
    done = true;
    dialog.removeEventListener("cancel", onCancel);
    if (dialog.open) dialog.close();
    if (ok) { if (options && options.confirm) options.confirm(); }
    else if (options && options.back) options.back();
  };
  const onCancel = (event) => {
    event.preventDefault();
    finish(false);
  };
  dialog.addEventListener("cancel", onCancel);
  back.addEventListener("click", () => finish(false));
  if (confirmBtn) confirmBtn.addEventListener("click", () => finish(true));
  dialog.showModal();
  dialog.focus();
}
function gateAdultPage() {
  const poster = document.querySelector(".poster img[data-slug]");
  if (!poster || typeof DEMO === "undefined") return;
  const item = DEMO.titles.find((title) => title.slug === poster.dataset.slug);
  if (!item || item.age !== "18+" || (ageConfirmed() && !hideAdult())) return;
  const content = document.getElementById("content");
  if (content) content.inert = true;
  openAgeGate({
    hideOnly: hideAdult(),
    confirm() {
      if (content) content.inert = false;
      releaseAdult();
    },
    back() {
      if (history.length > 1) history.back();
      else location.href = "catalog.html";
    }
  });
}

applyAdultCollections();
paintGenreCovers();
paintSafeImages();
armAdultCards();
gateAdultPage();

document.addEventListener("click", (event) => {
  if (ageConfirmed() || hideAdult()) return;
  const card = event.target.closest("[data-card][data-age='18+']");
  if (card && !card.hidden) {
    event.preventDefault();
    openAgeGate({ confirm: releaseAdult });
    return;
  }
  const hit = event.target.closest(".search-hit[data-age='18+'], #search-results [data-age='18+']");
  if (!hit) return;
  event.preventDefault();
  openAgeGate({ confirm: releaseAdult });
});
document.addEventListener("keydown", (event) => {
  if (event.key !== "Enter" && event.key !== " ") return;
  const card = event.target.closest("[data-card][data-age='18+'][role='button']");
  if (!card) return;
  event.preventDefault();
  openAgeGate({ confirm: releaseAdult });
});
document.querySelectorAll(".account-menu a[href='index.html']").forEach((link) => {
  if (link.textContent.trim() !== "Выйти") return;
  link.addEventListener("click", () => {
    try { sessionStorage.removeItem("anime-age-until"); } catch (e) {}
    writeAgeBag({ ageUntil: 0 });
  });
});
const hideAdultBox = document.getElementById("hide-adult");
if (hideAdultBox) {
  try { hideAdultBox.checked = hideAdult(); } catch (e) {}
  hideAdultBox.form.addEventListener("submit", () => {
    const on = hideAdultBox.checked ? "1" : "0";
    try { localStorage.setItem("anime-hide-adult", on); } catch (e) {}
    writeAgeBag({ hideAdult: on });
  });
}
