// The sign-out confirmation page (templates/logout.tpl) loads no bundle, so this
// does there what src/components/blockDrafts.js's installLogoutDraftClear does
// everywhere else: signing out removes every locally kept block draft. Keep the
// two in step (the key prefix is DRAFT_PREFIX there).
(function () {
  document.addEventListener('submit', function (event) {
    try {
      var action = event.target.getAttribute('action');
      if (new URL(action, location.href).pathname !== '/logout') return;
      var storage = window.localStorage;
      for (var i = storage.length - 1; i >= 0; i--) {
        var key = storage.key(i);
        if (key && key.indexOf('mah-block-draft:') === 0) storage.removeItem(key);
      }
    } catch (e) {
      // No storage, no drafts.
    }
  }, true);
})();
