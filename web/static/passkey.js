// Ключи доступа администратора (ADR 0023): вход вместо кода и добавление ключа. Без поддержки
// WebAuthn или при отмене — остаётся вход по коду. Параметры и вызов — только с этого сайта (POST с _csrf).
(function () {
  'use strict';
  if (!window.PublicKeyCredential || !navigator.credentials || !window.fetch) return;
  var PKC = window.PublicKeyCredential;

  function b64urlToBuf(s) {
    s = String(s).replace(/-/g, '+').replace(/_/g, '/');
    while (s.length % 4) s += '=';
    var bin = atob(s), out = new Uint8Array(bin.length);
    for (var i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out.buffer;
  }
  function bufToB64url(b) {
    var bytes = new Uint8Array(b), s = '';
    for (var i = 0; i < bytes.length; i++) s += String.fromCharCode(bytes[i]);
    return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  }
  function ids(list) {
    return (list || []).map(function (c) { var o = Object.assign({}, c); o.id = b64urlToBuf(c.id); return o; });
  }
  function creationOptions(pk) {
    if (PKC.parseCreationOptionsFromJSON) return PKC.parseCreationOptionsFromJSON(pk);
    var o = Object.assign({}, pk);
    o.challenge = b64urlToBuf(pk.challenge);
    o.user = Object.assign({}, pk.user, { id: b64urlToBuf(pk.user.id) });
    o.excludeCredentials = ids(pk.excludeCredentials);
    return o;
  }
  function requestOptions(pk) {
    if (PKC.parseRequestOptionsFromJSON) return PKC.parseRequestOptionsFromJSON(pk);
    var o = Object.assign({}, pk);
    o.challenge = b64urlToBuf(pk.challenge);
    o.allowCredentials = ids(pk.allowCredentials);
    return o;
  }
  function toJSON(cred) {
    if (typeof cred.toJSON === 'function') return JSON.stringify(cred.toJSON());
    var r = cred.response, resp = { clientDataJSON: bufToB64url(r.clientDataJSON) };
    if (r.attestationObject) {
      resp.attestationObject = bufToB64url(r.attestationObject);
      if (r.getTransports) resp.transports = r.getTransports();
    } else {
      resp.authenticatorData = bufToB64url(r.authenticatorData);
      resp.signature = bufToB64url(r.signature);
      if (r.userHandle) resp.userHandle = bufToB64url(r.userHandle);
    }
    return JSON.stringify({ id: cred.id, rawId: bufToB64url(cred.rawId), type: cred.type, response: resp,
      clientExtensionResults: cred.getClientExtensionResults ? cred.getClientExtensionResults() : {} });
  }
  function post(url, fields) {
    var body = new URLSearchParams();
    Object.keys(fields).forEach(function (k) { body.append(k, fields[k]); });
    return fetch(url, { method: 'POST', body: body, credentials: 'same-origin', redirect: 'error',
      headers: { 'Accept': 'application/json' } }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (j) { return { ok: r.ok, status: r.status, json: j }; });
    });
  }

  // Вход: сессия после пароля, ключ вместо кода.
  var login = document.querySelector('[data-passkey-login]');
  if (login) {
    var lform = login.querySelector('[data-passkey-form]');
    var lstatus = login.querySelector('[data-passkey-status]');
    var start = login.querySelector('[data-passkey-start]');
    login.hidden = false;
    start.addEventListener('click', function () {
      start.disabled = true;
      lstatus.textContent = 'Подтвердите вход на устройстве…';
      post('/admin/passkey/options', { _csrf: lform.elements._csrf.value }).then(function (r) {
        if (!r.ok || !r.json.publicKey) throw new Error('options');
        return navigator.credentials.get({ publicKey: requestOptions(r.json.publicKey) });
      }).then(function (cred) {
        if (!cred) throw new Error('cancel');
        lform.elements.credential.value = toJSON(cred);
        lform.submit();
      }).catch(function () {
        start.disabled = false;
        lstatus.textContent = 'Вход по ключу не выполнен. Попробуйте ещё раз или введите код.';
      });
    });
  }

  // Добавление ключа: сначала код (сервер проверяет его до выдачи параметров), затем устройство.
  var reg = document.querySelector('[data-passkey-register]');
  if (reg) {
    var rstatus = reg.querySelector('[data-passkey-status]');
    var submit = reg.querySelector('[data-passkey-submit]');
    submit.disabled = false;
    rstatus.textContent = '';
    var msgs = { code: 'Неверный код.', limit: 'Достигнут предел ключей.', throttled: 'Слишком много попыток. Войдите снова.',
      enroll_code: 'Первый ключ добавляется по коду регистрации от администратора сервера.' };
    // Регистрация по коду из bin/admin passkey-enroll (ADR 0027): свой адрес параметров, без поля кода TOTP.
    var optionsURL = reg.getAttribute('data-options') || '/admin/passkeys/options';
    var codeField = reg.elements.code;
    reg.addEventListener('submit', function (ev) {
      if (reg.elements.credential.value) return;
      ev.preventDefault();
      submit.disabled = true;
      rstatus.textContent = 'Подтвердите создание ключа на устройстве…';
      var fields = { _csrf: reg.elements._csrf.value };
      if (codeField) fields.code = codeField.value;
      post(optionsURL, fields).then(function (r) {
        if (!r.ok || !r.json.publicKey) {
          var e = new Error('options'); e.msg = msgs[r.json.error]; e.status = r.status; throw e;
        }
        return navigator.credentials.create({ publicKey: creationOptions(r.json.publicKey) });
      }).then(function (cred) {
        if (!cred) throw new Error('cancel');
        reg.elements.credential.value = toJSON(cred);
        if (codeField) codeField.value = '';
        reg.submit();
      }).catch(function (e) {
        if (e && e.status === 429) { window.location.assign(codeField ? '/login' : '/admin/enroll'); return; }
        submit.disabled = false;
        if (codeField) codeField.value = '';
        rstatus.textContent = (e && e.msg) || (codeField ? 'Ключ не добавлен. Введите новый код и попробуйте ещё раз.' : 'Ключ не добавлен. Попробуйте ещё раз.');
      });
    });
  }

  // Вход вместо пароля: usernameless (discoverable) assertion, затем форма POST и TOTP (ADR 0062).
  var discover = document.querySelector('[data-passkey-discover]');
  if (discover) {
    var dform = document.querySelector('[data-passkey-discover-form]');
    var dstatus = discover.querySelector('[data-passkey-discover-status]');
    var dstart = discover.querySelector('[data-passkey-discover-start]');
    discover.hidden = false;
    dstart.addEventListener('click', function () {
      dstart.disabled = true;
      dstatus.textContent = 'Подтвердите вход на устройстве…';
      post('/login/passkey/options', { _csrf: dform.elements._csrf.value }).then(function (r) {
        if (r.status === 429) { var e = new Error('throttled'); e.status = 429; throw e; }
        if (!r.ok || !r.json.publicKey) throw new Error('options');
        return navigator.credentials.get({ publicKey: requestOptions(r.json.publicKey) });
      }).then(function (cred) {
        if (!cred) throw new Error('cancel');
        dform.elements.credential.value = toJSON(cred);
        dform.submit();
      }).catch(function (e) {
        dstart.disabled = false;
        if (e && e.status === 429) {
          dstatus.textContent = 'Слишком много попыток входа. Попробуйте позже.';
          return;
        }
        dstatus.textContent = 'Вход по ключу не выполнен. Войдите с именем и паролем.';
      });
    });
  }


  // Подтверждение критического действия ключом (ADR 0064): параметры, assertion, POST той же формы.
  var actionForms = document.querySelectorAll('form[data-action-passkey]');
  if (actionForms.length) {
    var msgs = {
      no_passkey: 'Чтобы подтвердить это действие, добавьте ключ доступа на странице «Ключи доступа».',
      throttled: 'Слишком много попыток. Попробуйте позже.',
      invalid: 'Ключ доступа не подтверждён. Действие не выполнено.'
    };
    actionForms.forEach(function (form) {
      var status = form.querySelector('[data-action-passkey-status]');
      var submit = form.querySelector('button[type="submit"]');
      form.addEventListener('submit', function (ev) {
        if (form.elements.credential && form.elements.credential.value) return;
        ev.preventDefault();
        if (submit) submit.disabled = true;
        if (status) status.textContent = 'Подтвердите действие на устройстве…';
        var fields = {
          _csrf: form.elements._csrf.value,
          action: form.getAttribute('data-action') || '',
          target_type: form.getAttribute('data-target-type') || '',
          target_id: form.getAttribute('data-target-id') || '',
          params: form.getAttribute('data-params') || ''
        };
        post('/admin/action-passkey/options', fields).then(function (r) {
          if (r.status === 429) { var e = new Error('throttled'); e.status = 429; e.msg = msgs.throttled; throw e; }
          if (r.json && r.json.error === 'no_passkey') { var e2 = new Error('no_passkey'); e2.msg = msgs.no_passkey; throw e2; }
          if (!r.ok || !r.json.publicKey) throw new Error('options');
          return navigator.credentials.get({ publicKey: requestOptions(r.json.publicKey) });
        }).then(function (cred) {
          if (!cred) throw new Error('cancel');
          form.elements.credential.value = toJSON(cred);
          form.submit();
        }).catch(function (e) {
          if (submit) submit.disabled = false;
          if (status) status.textContent = (e && e.msg) || msgs.invalid;
        });
      });
    });
  }

})();
