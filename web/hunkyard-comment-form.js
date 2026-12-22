(function () {
  'use strict';

  /**
   * createForm(opts) → { el, focus, getBody, setBody, destroy }
   *
   * Shared comment form creation used by both code-review and live-mode.
   * The caller decides WHERE to insert and WHAT to do on submit/cancel.
   *
   * opts:
   *   formKey          — unique form ID (for draft, data-attribute)
   *   headerText       — header label (e.g. 'Comment on lines 5-10')
   *   initialBody      — pre-fill text (from draft or editing)
   *   placeholder      — textarea placeholder
   *   submitLabel      — submit button text ('Comment', 'Save', 'Reply')
   *   onSubmit(body)   — called with trimmed body on submit
   *   onCancel()       — called on cancel (after confirm if dirty)
   *   onInput(body)    — called on every input (for draft saving)
   *   confirmDiscard   — function returning bool; gates Escape cancel
   *   autoFocus        — focus textarea on creation (default false)
   *   compact          — smaller form for replies (default false)
   *   showHeader       — show the header element (default true)
   *   showTemplates    — show template bar (default true)
   *   extraButtons     — array of { className, innerHTML, title, onClick }
   */
  function createForm(opts) {
    opts = opts || {};

    var wrapper = document.createElement('div');
    wrapper.className = 'comment-form-wrapper' + (opts.compact ? ' comment-form-wrapper--compact' : '');

    var form = document.createElement('div');
    form.className = 'comment-form';
    if (opts.formKey) form.dataset.formKey = opts.formKey;

    if (opts.showHeader !== false && opts.headerText) {
      var header = document.createElement('div');
      header.className = 'comment-form-header';
      header.textContent = opts.headerText;
      form.appendChild(header);
    }

    var textarea = document.createElement('textarea');
    textarea.placeholder = opts.placeholder || 'Leave a comment... (Ctrl+Enter to submit, Escape to cancel)';
    if (opts.formKey) textarea.dataset.formKey = opts.formKey;
    if (opts.initialBody) textarea.value = opts.initialBody;

    // Wire image uploads if available
    if (window.hunkyard && window.hunkyard.shared && window.hunkyard.shared.attachImageUploads) {
      window.hunkyard.shared.attachImageUploads(textarea);
    }

    // Input handler for draft saving
    if (typeof opts.onInput === 'function') {
      textarea.addEventListener('input', function () {
        opts.onInput(textarea.value);
      });
    }

    // Keyboard shortcuts
    textarea.addEventListener('keydown', function (e) {
      if (e.isComposing) return;
      if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        doSubmit();
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        doCancelFromEsc();
      }
    });

    form.appendChild(textarea);

    // Actions bar
    var actions = document.createElement('div');
    actions.className = 'comment-form-actions';

    var cancelBtn = document.createElement('button');
    cancelBtn.type = 'button';
    cancelBtn.className = 'btn btn-sm';
    cancelBtn.textContent = 'Cancel';
    cancelBtn.addEventListener('click', doCancel);

    var submitBtn = document.createElement('button');
    submitBtn.type = 'button';
    submitBtn.className = 'btn btn-sm btn-primary';
    submitBtn.textContent = opts.submitLabel || 'Comment';
    submitBtn.addEventListener('click', doSubmit);

    actions.appendChild(cancelBtn);
    actions.appendChild(submitBtn);

    // Extra buttons (e.g. "Send now" for agent)
    if (opts.extraButtons && opts.extraButtons.length) {
      for (var i = 0; i < opts.extraButtons.length; i++) {
        var spec = opts.extraButtons[i];
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = spec.className || 'btn btn-sm';
        if (spec.innerHTML) btn.innerHTML = spec.innerHTML;
        if (spec.title) btn.title = spec.title;
        if (typeof spec.onClick === 'function') {
          btn.addEventListener('click', spec.onClick);
        }
        actions.appendChild(btn);
      }
    }

    form.appendChild(actions);

    var syncSubmit = function () {};
    if (window.hunkyard && window.hunkyard.shared && window.hunkyard.shared.disableWhileEmpty) {
      syncSubmit = window.hunkyard.shared.disableWhileEmpty(textarea, [submitBtn]);
    }

    // Template bar integration
    if (opts.showTemplates !== false && window.hunkyard && window.hunkyard.commentTemplates &&
        typeof window.hunkyard.commentTemplates.buildTemplateBar === 'function') {
      try {
        var bar = window.hunkyard.commentTemplates.buildTemplateBar({
          onInsert: function (text) {
            textarea.value = text;
            textarea.focus();
            textarea.dispatchEvent(new Event('input', { bubbles: true }));
          },
        });
        if (bar) form.insertBefore(bar, actions);
      } catch (_) {}
    }

    wrapper.appendChild(form);

    if (opts.autoFocus) {
      requestAnimationFrame(function () { textarea.focus(); });
    }

    function doSubmit() {
      var body = textarea.value.trim();
      if (!body) { textarea.focus(); return; }
      if (typeof opts.onSubmit === 'function') opts.onSubmit(body);
    }

    function doCancel() {
      if (typeof opts.onCancel === 'function') opts.onCancel();
    }

    function doCancelFromEsc() {
      if (typeof opts.confirmDiscard === 'function') {
        if (!opts.confirmDiscard()) return;
      } else {
        var dirty = textarea.value.trim().length > 0 && textarea.value !== (opts.initialBody || '');
        if (dirty && !window.confirm('Discard comment?')) return;
      }
      doCancel();
    }

    return {
      el: wrapper,
      focus: function () { textarea.focus(); },
      getBody: function () { return textarea.value; },
      setBody: function (v) { textarea.value = v; syncSubmit(); },
      getTextarea: function () { return textarea; },
      destroy: function () { wrapper.remove(); },
    };
  }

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

  var api = { createForm: createForm, attachTemplates: attachTemplates, buildLabelPicker: buildLabelPicker, COMMENT_LABELS: COMMENT_LABELS };

  if (typeof window !== 'undefined') {
    window.hunkyard = window.hunkyard || {};
    window.hunkyard.commentForm = api;
  }

  if (typeof module === 'object' && module.exports) {
    module.exports = api;
  }
})();
