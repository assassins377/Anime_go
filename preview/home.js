// Один HTML-файл: главная и отдельное адресуемое представление списка «В тренде».
// Коллекция берётся только из секции Grok, не из всех карточек каталога.
(() => {
  const section = document.getElementById('trending');
  if (!section) return;
  const allTrending = new URLSearchParams(location.search).get('list') === 'trend';
  const cards = [...section.querySelectorAll('[data-card]')];
  cards.forEach((card, index) => { card.hidden = !allTrending && index >= 10; });
  if (!allTrending) return;

  document.title = 'В тренде — все аниме — Hentaiplus';
  document.body.dataset.view = 'trending';
  document.getElementById('home-heading').textContent = 'Все аниме в тренде';
  section.querySelector('.section-lead').textContent =
    'Все тайтлы из списка «В тренде» за последние 7 дней';
  section.querySelector('.section-more').hidden = true;
  document.querySelector('.trending-back').hidden = false;
  document.querySelectorAll('.home > div > .section-block').forEach((item) => {
    item.hidden = item !== section;
  });
})();

// Персональный блок появляется только у демонстрационного входа ?auth=user.
// Гостевой HTML его не содержит: гость, незавершённая сессия и неподтверждённая почта его не видят.
(() => {
  if (typeof setTimeout !== 'function' || typeof document.createElement !== 'function') return;
  const unfinishedTitle = 'Пепел академии';
  let dismissed = false;

  function copy(en) {
    return en ? {
      login: 'SIGN IN',
      continueTitle: 'Continue watching',
      history: 'All history',
      episode: 'Season 1 · Episode 3',
      resume: 'Continue from 00:04',
      dismiss: 'Remove',
      unfinished: 'Unfinished episode',
      progress: 'Continue from 00:04',
      home: 'Home — Hentaiplus',
      homeHeading: 'Home',
      menu: ['Profile', 'Create', 'Settings', 'Admin', 'Sign out'],
      account: 'Open profile menu',
      bell: 'Notifications: unread',
      trend: 'Trending — all anime — Hentaiplus',
      heading: 'All trending anime',
      latestTitle: 'Latest episodes',
      latestLead: 'Recently published episodes. This is a public list, not watch history.',
      announceTitle: 'Sample announcement',
      announceBody: 'This is a site-wide notice under the header. It does not go into personal notifications.',
      announceClose: 'Dismiss announcement',
    } : {
      login: 'ВОЙТИ',
      continueTitle: 'Продолжить просмотр',
      history: 'Вся история',
      episode: 'Сезон 1 · Серия 3',
      resume: 'Продолжить с 00:04',
      dismiss: 'Убрать',
      unfinished: 'Есть недосмотренная серия',
      progress: 'Продолжить с 00:04',
      home: 'Главная — Hentaiplus',
      homeHeading: 'Главная',
      menu: ['Профиль', 'Создать', 'Настройки', 'Админ-панель', 'Выйти'],
      account: 'Открыть меню профиля',
      bell: 'Уведомления: есть непрочитанные',
      trend: 'В тренде — все аниме — Hentaiplus',
      heading: 'Все аниме в тренде',
      latestTitle: 'Последние серии',
      latestLead: 'Недавно опубликованные серии. Это общий список, а не история просмотра.',
      announceTitle: 'Пример объявления',
      announceBody: 'Это общее объявление под шапкой. В личные уведомления оно не приходит.',
      announceClose: 'Закрыть объявление',
    };
  }

  function signedIn() {
    return new URLSearchParams(location.search).get('auth') === 'user';
  }

  function english() {
    return document.documentElement.lang === 'en';
  }

  function keepDemo(href) {
    const url = new URL(href, location.href);
    if (signedIn()) url.searchParams.set('auth', 'user');
    else url.searchParams.delete('auth');
    const search = url.searchParams.toString();
    return `index.html${search ? `?${search}` : ''}`;
  }

  function paintMarks(text) {
    document.querySelectorAll('[data-card]').forEach((card) => {
      const slot = card.querySelector('.unwatched-slot');
      if (!slot) return;
      slot.replaceChildren();
      card.removeAttribute('title');
      if (!signedIn() || card.dataset.name !== unfinishedTitle) {
        if ((card.getAttribute('aria-label') || '').includes(text)) card.removeAttribute('aria-label');
        return;
      }
      const mark = document.createElement('span');
      mark.className = 'unwatched-mark';
      mark.setAttribute('aria-hidden', 'true');
      const note = document.createElement('span');
      note.className = 'sr';
      note.textContent = text;
      slot.append(mark, note);
      card.setAttribute('aria-label', `${card.dataset.name}. ${text}`);
      card.setAttribute('title', text);
    });
  }

  function paintContinue(text) {
    const section = document.getElementById('continue');
    if (!section) return;
    section.querySelector('h2').textContent = text.continueTitle;
    const history = section.querySelector('.continue-history');
    history.textContent = text.history;
    section.querySelector('.continue-episode').textContent = text.episode;
    section.querySelector('.continue-resume').textContent = text.resume;
    section.querySelector('.continue-progress').setAttribute('aria-valuetext', text.progress);
    section.querySelector('.continue-dismiss').textContent = text.dismiss;
  }

  function ensureContinue(text) {
    const trendingOnly = new URLSearchParams(location.search).get('list') === 'trend';
    const current = document.getElementById('continue');
    if (!signedIn() || dismissed) {
      if (current) current.remove();
      return;
    }
    const section = current || document.createElement('section');
    if (!current) {
      section.className = 'section-block';
      section.id = 'continue';
      section.innerHTML = `
        <div class="section-head"><div><h2></h2></div><a class="section-more continue-history" href="history.html"></a></div>
        <div class="home-grid"><article class="continue-card">
          <a class="card" href="episode.html">
            <div class="card-art"><span class="age-mini">16+</span><div class="ph ph-b"></div></div>
            <div class="continue-progress" role="progressbar" aria-valuemin="0" aria-valuemax="1440" aria-valuenow="240"><span style="width:16.67%"></span></div>
            <p class="card-title">${unfinishedTitle}</p>
            <p class="card-meta continue-episode"></p>
            <p class="card-score continue-resume"></p>
          </a>
          <button class="continue-dismiss" type="button"></button>
        </article></div>`;
      const column = document.querySelector('.home > div');
      const anchor = document.getElementById('latest') || document.getElementById('trending');
      column.insertBefore(section, anchor);
      const source = document.querySelector('#trending [data-name="Пепел академии"] .card-art img');
      const target = section.querySelector('.card-art .ph');
      if (source && target) target.replaceWith(source.cloneNode(true));
      section.querySelector('.continue-dismiss').addEventListener('click', () => {
        dismissed = true;
        section.remove();
      });
    }
    section.hidden = trendingOnly;
    paintContinue(text);
  }

  function paint() {
    const text = copy(english());
    const login = document.querySelector('.login-label');
    if (login) login.textContent = text.login;
    document.querySelectorAll('[data-menu]').forEach((item, index) => { item.textContent = text.menu[index]; });
    const accountBtn = document.querySelector('.avatar-btn');
    if (accountBtn) accountBtn.setAttribute('aria-label', text.account);
    const bell = document.querySelector('.bell');
    if (bell) bell.setAttribute('aria-label', text.bell);
    if (signedIn()) {
      document.body.dataset.auth = 'user';
      document.querySelectorAll('a.brand, a.trending-back, a.section-more, a[data-nav="home"]').forEach((link) => {
        const href = link.getAttribute('href') || '';
        if (href === 'index.html' || href.startsWith('index.html?')) link.setAttribute('href', keepDemo(href));
      });
    }
    const params = new URLSearchParams(location.search);
    if (params.get('list') === 'trend') {
      document.title = text.trend;
      const heading = document.getElementById('home-heading');
      if (heading) heading.textContent = text.heading;
    } else if (document.body.dataset.nav === 'home') {
      document.title = text.home;
      const heading = document.getElementById('home-heading');
      if (heading) heading.textContent = text.homeHeading;
    }
    ensureContinue(text);
    paintMarks(text.unfinished);
    paintLatest(text);
    paintAnnouncement(text);
  }

  function paintLatest(text) {
    const title = document.getElementById('latest-title');
    if (title) title.textContent = text.latestTitle;
    const lead = document.getElementById('latest-lead');
    if (lead) lead.textContent = text.latestLead;
    document.querySelectorAll('#latest [data-en]').forEach((node) => {
      if (!node.dataset.ru) node.dataset.ru = node.textContent;
      node.textContent = english() ? node.dataset.en : node.dataset.ru;
    });
  }

  const banner = document.getElementById('site-announcement');
  const bannerKey = banner ? `hp-announcement:${banner.dataset.id}:${banner.dataset.version}` : '';

  function announcementDismissed() {
    if (!bannerKey) return false;
    try { return sessionStorage.getItem(bannerKey) === '1'; } catch (error) { return false; }
  }

  function paintAnnouncement(text) {
    if (!banner) return;
    banner.hidden = announcementDismissed();
    banner.querySelector('.announcement-title').textContent = text.announceTitle;
    banner.querySelector('.announcement-body').textContent = text.announceBody;
    banner.querySelector('.announcement-dismiss').setAttribute('aria-label', text.announceClose);
  }

  if (banner) {
    banner.querySelector('.announcement-dismiss').addEventListener('click', () => {
      try { sessionStorage.setItem(bannerKey, '1'); } catch (error) {}
      banner.hidden = true;
    });
  }

  setTimeout(() => {
    paint();
    document.querySelectorAll('[data-locale]').forEach((button) => button.addEventListener('click', paint));
  }, 0);
})();
