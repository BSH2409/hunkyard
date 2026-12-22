(function () {
  'use strict';

  // attachTemplates puts the saved templates above the textarea and a
  // "+ Template" button at the start of the actions row. It returns that
  // button's group, for a caller's own editing buttons.
  function attachTemplates(textarea, actions) {
    var templateBar = window.hunkyard.commentTemplates.buildTemplateBar({
      onInsert: function (body) {
        var start = textarea.selectionStart;
        var end = textarea.selectionEnd;
        // Start the template on its own line unless the cursor is already at a line start.
        var text = start > 0 && textarea.value[start - 1] !== '\n' ? '\n' + body : body;
        textarea.value = textarea.value.substring(0, start) + text + textarea.value.substring(end);
        textarea.selectionStart = textarea.selectionEnd = start + text.length;
        textarea.focus();
        textarea.dispatchEvent(new Event('input'));
      }
    });

    var saveTemplateBtn = document.createElement('button');
    saveTemplateBtn.type = 'button';
    saveTemplateBtn.className = 'btn btn-sm';
    saveTemplateBtn.textContent = '+ Template';
    saveTemplateBtn.addEventListener('click', function () {
      showSaveTemplateDialog(textarea, templateBar);
    });

    var group = document.createElement('div');
    group.className = 'comment-form-actions-left';
    group.appendChild(saveTemplateBtn);

    actions.prepend(group);
    textarea.before(templateBar);
    return group;
  }

  function showSaveTemplateDialog(textarea, templateBar) {
    var text = textarea.value.trim();
    if (!text) {
      textarea.focus();
      return;
    }
    var overlay = document.createElement('dialog');
    overlay.className = 'modal save-template-overlay';
    overlay.setAttribute('aria-labelledby', 'saveTemplateHeading');

    var dialog = document.createElement('div');
    dialog.className = 'modal-body';

    var title = document.createElement('h3');
    title.className = 'modal-title';
    title.id = 'saveTemplateHeading';
    title.textContent = 'Save as template';
    dialog.appendChild(title);

    var desc = document.createElement('p');
    desc.className = 'modal-text';
    desc.textContent = 'Give the template a short title, edit its text, then save.';
    dialog.appendChild(desc);

    var titleInput = document.createElement('input');
    titleInput.type = 'text';
    titleInput.className = 'save-template-input save-template-title';
    titleInput.placeholder = 'Title (optional)';
    titleInput.setAttribute('aria-label', 'Template title');
    dialog.appendChild(titleInput);

    var input = document.createElement('textarea');
    input.className = 'save-template-input';
    input.setAttribute('aria-label', 'Template text');
    input.value = text;
    input.rows = 3;
    dialog.appendChild(input);

    var btns = document.createElement('div');
    btns.className = 'modal-footer';

    function close() {
      window.hunkyard.shared.closeModal(overlay);
      overlay.remove();
      textarea.focus();
    }

    var cancelBtn = document.createElement('button');
    cancelBtn.type = 'button';
    cancelBtn.className = 'btn';
    cancelBtn.textContent = 'Cancel';
    cancelBtn.addEventListener('click', close);

    var saveBtn = document.createElement('button');
    saveBtn.type = 'button';
    saveBtn.className = 'btn btn-primary';
    saveBtn.textContent = 'Save';
    saveBtn.addEventListener('click', function() {
      var val = input.value.trim();
      if (!val) return;
      templateBar._saveNew(titleInput.value.trim(), val);
      close();
    });

    btns.appendChild(cancelBtn);
    btns.appendChild(saveBtn);
    dialog.appendChild(btns);

    window.hunkyard.shared.bindSubmitCancelKeys(input, function() { saveBtn.click(); }, close, { stopPropagation: false });
    window.hunkyard.shared.bindSubmitCancelKeys(titleInput, function() { saveBtn.click(); }, close, { stopPropagation: false });

    overlay.appendChild(dialog);
    overlay.addEventListener('click', function(e) {
      if (e.target === overlay) close();
    });
    document.body.appendChild(overlay);
    window.hunkyard.shared.openModal(overlay, { focus: titleInput, onCancel: close });
  }

  var COMMENT_LABELS = ['nit', 'issue', 'suggestion', 'praise', 'question'];

  // buildLabelPicker renders one-tap label chips (one label at a time) and a
  // blocking toggle. getValue() returns { label, blocking }; initial, in the
  // same shape, restores a draft's choice.
  function buildLabelPicker(initial) {
    var el = document.createElement('div');
    el.className = 'comment-label-picker';
    var value = { label: (initial && initial.label) || '', blocking: !!(initial && initial.blocking) };
    var buttons = [];
    function chip(text, data) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'comment-label-chip';
      btn.textContent = text;
      Object.keys(data).forEach(function (k) { btn.dataset[k] = data[k]; });
      btn.setAttribute && btn.setAttribute('aria-pressed', 'false');
      el.appendChild(btn);
      buttons.push(btn);
      return btn;
    }
    function sync() {
      buttons.forEach(function (b) {
        var on = b.dataset.blocking === 'true' ? value.blocking : b.dataset.label === value.label;
        b.className = 'comment-label-chip' + (on ? ' active' : '');
        if (b.setAttribute) b.setAttribute('aria-pressed', on ? 'true' : 'false');
      });
    }
    COMMENT_LABELS.forEach(function (label) {
      chip(label, { label: label }).addEventListener('click', function () {
        value.label = value.label === label ? '' : label;
        sync();
      });
    });
    chip('blocking', { blocking: 'true' }).addEventListener('click', function () {
      value.blocking = !value.blocking;
      sync();
    });
    sync();
    return { el: el, getValue: function () { return { label: value.label, blocking: value.blocking }; } };
  }

  var api = { attachTemplates: attachTemplates, buildLabelPicker: buildLabelPicker, COMMENT_LABELS: COMMENT_LABELS };

  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.commentForm = api;
  }

  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
