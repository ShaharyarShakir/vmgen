/* vmgen web UI behaviour. No inline scripts are allowed by the CSP, so everything is wired here by data attributes. */
(function () {
  "use strict";
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var store = {
    get: function (k) { try { return localStorage.getItem(k); } catch (_) { return null; } },
    set: function (k, v) { try { localStorage.setItem(k, v); } catch (_) {} },
  };

  /* theme + sidebar */
  document.addEventListener("click", function (e) {
    var el = e.target.closest("button, a, [data-copy], [data-open]");
    if (!el) return;
    if (el.id === "theme") {
      var root = document.documentElement;
      var dark = root.getAttribute("data-theme") === "dark" ||
        (!root.getAttribute("data-theme") && matchMedia("(prefers-color-scheme: dark)").matches);
      var next = dark ? "light" : "dark";
      root.setAttribute("data-theme", next);
      store.set("vmgen.theme", next);
    } else if (el.id === "rail") {
      store.set("vmgen.rail", document.documentElement.classList.toggle("rail") ? "1" : "0");
    } else if (el.id === "burger") {
      $("#side").classList.toggle("open");
    } else if (el.matches("#side a")) {
      $("#side").classList.remove("open");
    }
  });

  /* dialogs: data-open="#id" opens, data-close closes, #hash opens on load */
  function openDialog(d) {
    if (!d || d.open) return;
    d.showModal();
    var f = d.querySelector("input:not([type=hidden]):not([type=checkbox]), select");
    if (f) f.focus();
  }
  document.addEventListener("click", function (e) {
    var o = e.target.closest("[data-open]");
    if (o) {
      e.preventDefault();
      var dd = $(o.getAttribute("data-open"));
      var fill = o.getAttribute("data-fill"); /* data-fill="field=value" preselects a field in the dialog */
      if (dd && fill) { var kv = fill.split("="), fld = dd.querySelector('[name="' + kv[0] + '"]'); if (fld) fld.value = kv.slice(1).join("="); }
      openDialog(dd); return;
    }
    var c = e.target.closest("[data-close]");
    if (c) { var d = c.closest("dialog"); if (d) d.close(); return; }
    if (e.target.tagName === "DIALOG" && e.target.id !== "confirm") e.target.close(); /* click on the backdrop */
  });
  /* data-kind-select: show only the fields (data-kinds="a b") that apply to the chosen kind */
  function applyKind(sel) {
    var form = sel.closest("form"), k = sel.value;
    form.querySelectorAll("[data-kinds]").forEach(function (el) {
      var on = el.getAttribute("data-kinds").split(" ").indexOf(k) >= 0;
      el.hidden = !on;
      el.querySelectorAll("input, select").forEach(function (i) { i.disabled = !on; });
    });
    var note = form.querySelector("[data-memnote]");
    if (note) note.textContent = k === "microshift" ? "MicroShift needs at least 2 GB; this is one node." : "Nodes use 2 GB each unless you set it. An 8 GB computer fits about 3 nodes.";
  }
  document.addEventListener("change", function (e) { if (e.target.matches("[data-kind-select]")) applyKind(e.target); });
  document.addEventListener("DOMContentLoaded", function () { document.querySelectorAll("[data-kind-select]").forEach(applyKind); });
  function fromHash() {
    var h = location.hash;
    if (h.length > 1) {
      var d = document.getElementById(h.slice(1));
      if (d && d.tagName === "DIALOG") { openDialog(d); history.replaceState(null, "", location.pathname + location.search); }
    }
  }
  document.addEventListener("DOMContentLoaded", fromHash);

  /* copy to clipboard */
  document.addEventListener("click", function (e) {
    var sz = e.target.closest("[data-preset-size]");
    if (sz) {
      e.preventDefault();
      var parts = sz.getAttribute("data-preset-size").split(",");
      var form = sz.closest("form") || document;
      var cpus = form.querySelector('[name="cpus"]');
      var ram = form.querySelector('[name="ram"]');
      var disk = form.querySelector('[name="disk"]');
      if (cpus && parts[0]) cpus.value = parts[0];
      if (ram && parts[1]) ram.value = parts[1];
      if (disk && parts[2]) disk.value = parts[2];
      sz.closest(".tags, .btnrow").querySelectorAll("[data-preset-size]").forEach(function (b) { b.classList.remove("pri"); });
      sz.classList.add("pri");
      return;
    }
    var st = e.target.closest("[data-preset-tools]");
    if (st) {
      e.preventDefault();
      var tools = st.getAttribute("data-preset-tools");
      var form = st.closest("form") || document;
      var fld = form.querySelector('[name="tools"]');
      if (fld) fld.value = tools;
      st.closest(".tags, .btnrow").querySelectorAll("[data-preset-tools]").forEach(function (b) { b.classList.remove("pri"); });
      st.classList.add("pri");
      return;
    }
    var c = e.target.closest("[data-copy]");
    if (!c) return;
    var text = c.getAttribute("data-copy");
    var done = function () { c.setAttribute("data-copied", ""); setTimeout(function () { c.removeAttribute("data-copied"); }, 1400); };
    if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(done, function () {});
    else {
      var t = document.createElement("textarea");
      t.value = text; document.body.appendChild(t); t.select();
      try { document.execCommand("copy"); done(); } catch (_) {}
      t.remove();
    }
  });

  /* a nicer confirmation than window.confirm for hx-confirm */
  document.addEventListener("htmx:confirm", function (e) {
    if (!e.detail.question) return;
    e.preventDefault();
    var d = $("#confirm");
    $("#confirm-body").textContent = e.detail.question;
    var yes = $("#confirm-yes"), no = $("#confirm-no");
    var finish = function (ok) {
      yes.onclick = no.onclick = null; d.onclose = null; d.close();
      if (ok) e.detail.issueRequest(true);
    };
    yes.onclick = function () { finish(true); };
    no.onclick = function () { finish(false); };
    d.onclose = function () { yes.onclick = no.onclick = null; };
    d.showModal();
    no.focus();
  });

  /* a refused form (422) still carries a toast to show; successful ones close their dialog */
  document.addEventListener("htmx:beforeSwap", function (e) {
    // swap "none" still applies the out-of-band toast but leaves the page's rows and the open dialog untouched
    if (e.detail.xhr.status === 422) {
      e.detail.shouldSwap = true; e.detail.isError = false; e.detail.swapOverride = "none";
      // the toast sits behind an open dialog, so show the reason inside the form as well
      var f = e.detail.requestConfig && e.detail.requestConfig.elt, dlg = f && f.closest && f.closest("dialog");
      if (dlg) {
        var m = /<span>([\s\S]*?)<\/span>/.exec(e.detail.serverResponse || "");
        var box = dlg.querySelector(".formerr");
        if (!box) {
          box = document.createElement("div"); box.className = "note formerr"; box.setAttribute("role", "alert");
          var body = dlg.querySelector(".dbody"); if (body) body.insertBefore(box, body.firstChild);
        }
        var tmp = document.createElement("div"); tmp.innerHTML = m ? m[1] : "That did not work.";
        box.textContent = tmp.textContent;
      }
    }
  });
  document.addEventListener("htmx:afterRequest", function (e) {
    var f = e.detail.elt;
    if (f && f.tagName === "FORM" && e.detail.successful && e.detail.xhr.status !== 422 && f.closest("dialog")) {
      var fe = f.closest("dialog").querySelector(".formerr"); if (fe) fe.remove();
      f.closest("dialog").close();
      f.reset();
    }
  });

  /* toasts fade after a few seconds (errors stay a little longer) */
  var host = document.getElementById("toast");
  if (host) {
    new MutationObserver(function (list) {
      list.forEach(function (m) {
        m.addedNodes.forEach(function (n) {
          if (n.nodeType !== 1) return;
          var ms = n.classList.contains("bad") ? 9000 : 6000;
          setTimeout(function () { n.classList.add("fade"); setTimeout(function () { n.remove(); }, 450); }, ms);
        });
      });
    }).observe(host, { childList: true });
  }

  /* "/" jumps to the page's search box */
  document.addEventListener("keydown", function (e) {
    if (e.key === "/" && !/INPUT|TEXTAREA|SELECT/.test(document.activeElement.tagName)) {
      var s = $("input[type=search]");
      if (s) { e.preventDefault(); s.focus(); }
    }
  });

  /* a checkbox marked data-submit-on-change submits its form as soon as it is toggled */
  document.addEventListener("change", function (e) {
    var t = e.target;
    if (t && t.hasAttribute && t.hasAttribute("data-submit-on-change") && t.form) { t.form.requestSubmit(); }
    var s = e.target.closest("[data-distro-select]");
    if (s) {
      var form = s.closest("form") || document;
      var targetInput = form.querySelector('[name="distro"]');
      var customWrap = form.querySelector("[data-distro-custom]");
      var customInput = form.querySelector("[data-distro-custom-input]");
      if (s.value === "custom") {
        if (customWrap) customWrap.removeAttribute("hidden");
        if (customInput) {
          if (targetInput) targetInput.value = customInput.value;
          customInput.focus();
        }
      } else {
        if (customWrap) customWrap.setAttribute("hidden", "");
        if (targetInput) targetInput.value = s.value;
      }
    }
  });

  document.addEventListener("input", function (e) {
    var ci = e.target.closest("[data-distro-custom-input]");
    if (ci) {
      var form = ci.closest("form") || document;
      var targetInput = form.querySelector('[name="distro"]');
      if (targetInput) targetInput.value = ci.value;
    }
  });

  /* Ctrl+K (or Cmd+K): jump to any page, machine, workspace or hub */
  (function () {
    var dlg = document.getElementById("palette"), q = document.getElementById("pal-q"), ul = document.getElementById("pal-list");
    if (!dlg || !dlg.showModal) { return; }
    var items = [], shown = [], sel = 0;
    function pages() {
      return Array.prototype.map.call(document.querySelectorAll(".side-nav a.navitem"), function (a) {
        return { t: a.getAttribute("title") || a.textContent.trim(), k: "page", h: a.getAttribute("href") };
      });
    }
    function draw() {
      var w = q.value.trim().toLowerCase();
      shown = items.filter(function (i) { return !w || (i.t + " " + i.k).toLowerCase().indexOf(w) >= 0; }).slice(0, 12);
      if (sel >= shown.length) { sel = 0; }
      ul.textContent = "";
      shown.forEach(function (i, n) {
        var li = document.createElement("li"), b = document.createElement("b"), s = document.createElement("span");
        b.textContent = i.t; s.textContent = i.k; li.appendChild(b); li.appendChild(s);
        li.setAttribute("role", "option");
        if (n === sel) { li.className = "on"; }
        li.addEventListener("mousedown", function (e) { e.preventDefault(); go(i); });
        ul.appendChild(li);
      });
    }
    function go(i) { if (i) { window.location.href = i.h; } }
    function open() {
      items = pages(); sel = 0; q.value = ""; draw();
      if (!dlg.open) { dlg.showModal(); }
      q.focus();
      fetch("/palette", { credentials: "same-origin" }).then(function (r) { return r.json(); })
        .then(function (more) { items = pages().concat(more); draw(); }).catch(function () {});
    }
    document.addEventListener("keydown", function (e) {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") { e.preventDefault(); open(); }
    });
    q.addEventListener("input", function () { sel = 0; draw(); });
    q.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown") { e.preventDefault(); sel = Math.min(sel + 1, shown.length - 1); draw(); }
      else if (e.key === "ArrowUp") { e.preventDefault(); sel = Math.max(sel - 1, 0); draw(); }
      else if (e.key === "Enter") { e.preventDefault(); go(shown[sel]); }
    });
    dlg.addEventListener("click", function (e) { if (e.target === dlg) { dlg.close(); } });
  })();

  /* File & Folder Picker with in-context + New Folder creation */
  (function () {
    var dlg = document.getElementById("dlg-picker");
    if (!dlg) return;

    var targetInput = null;
    var pickerMode = "dir";
    var currentData = null;
    var selectedPath = "";

    var crumbsEl = document.getElementById("picker-crumbs");
    var listEl = document.getElementById("picker-list");
    var searchEl = document.getElementById("picker-search");
    var selDisplay = document.getElementById("picker-selection-display");
    var mkdirBox = document.getElementById("picker-mkdir-box");
    var mkdirInput = document.getElementById("picker-mkdir-input");
    var upBtn = document.getElementById("picker-btn-up");

    function renderCrumbs(crumbs) {
      crumbsEl.innerHTML = "";
      if (!crumbs) return;
      crumbs.forEach(function (c, i) {
        var a = document.createElement("span");
        a.className = "picker-crumb" + (i === crumbs.length - 1 ? " current" : "");
        a.textContent = c.name;
        a.title = c.path;
        a.onclick = function () { loadPath(c.path); };
        crumbsEl.appendChild(a);
        if (i < crumbs.length - 1) {
          var sep = document.createElement("span");
          sep.className = "sep";
          sep.textContent = "/";
          crumbsEl.appendChild(sep);
        }
      });
      crumbsEl.scrollLeft = crumbsEl.scrollWidth;
    }

    function renderList() {
      listEl.innerHTML = "";
      if (!currentData) return;
      var query = (searchEl.value || "").toLowerCase().trim();
      var items = [];
      if (currentData.folders) {
        currentData.folders.forEach(function (f) {
          if (!query || f.name.toLowerCase().indexOf(query) >= 0) items.push(f);
        });
      }
      if (pickerMode === "file" && currentData.files) {
        currentData.files.forEach(function (f) {
          if (!query || f.name.toLowerCase().indexOf(query) >= 0) items.push(f);
        });
      }

      if (items.length === 0) {
        var empty = document.createElement("div");
        empty.className = "picker-empty";
        empty.textContent = query ? "No matching folders" : "Empty directory";
        listEl.appendChild(empty);
        return;
      }

      items.forEach(function (item) {
        var row = document.createElement("div");
        row.className = "picker-item" + (selectedPath === item.path ? " selected" : "");
        row.setAttribute("role", "option");

        var iconSvg = item.is_dir ?
          '<svg viewBox="0 0 24 24"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"></path></svg>' :
          '<svg viewBox="0 0 24 24"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"></path><polyline points="14 2 14 8 20 8"></polyline></svg>';

        row.innerHTML = iconSvg + '<span class="pname">' + item.name + '</span>' + (item.size ? '<span class="psize">' + Math.round(item.size/1024) + ' KB</span>' : '');

        row.addEventListener("click", function () {
          selectedPath = item.path;
          selDisplay.innerHTML = "Selected: <b>" + selectedPath + "</b>";
          listEl.querySelectorAll(".picker-item").forEach(function (el) { el.classList.remove("selected"); });
          row.classList.add("selected");
        });

        if (item.is_dir) {
          row.addEventListener("dblclick", function (e) {
            e.preventDefault();
            loadPath(item.path);
          });
        }

        listEl.appendChild(row);
      });
    }

    function loadPath(p) {
      searchEl.value = "";
      if (mkdirBox) mkdirBox.hidden = true;
      fetch("/picker/browse?mode=" + encodeURIComponent(pickerMode) + "&path=" + encodeURIComponent(p || ""), { credentials: "same-origin" })
        .then(function (r) { return r.json(); })
        .then(function (data) {
          currentData = data;
          selectedPath = data.current;
          selDisplay.innerHTML = "Selected: <b>" + selectedPath + "</b>";
          renderCrumbs(data.breadcrumbs);
          renderList();
        })
        .catch(function () {});
    }

    searchEl.addEventListener("input", renderList);

    upBtn.addEventListener("click", function () {
      if (currentData && currentData.parent && currentData.parent !== currentData.current) {
        loadPath(currentData.parent);
      }
    });

    document.getElementById("picker-btn-mkdir").addEventListener("click", function () {
      if (!mkdirBox) return;
      mkdirBox.hidden = !mkdirBox.hidden;
      if (!mkdirBox.hidden) {
        mkdirInput.value = "";
        mkdirInput.focus();
      }
    });

    document.getElementById("picker-mkdir-cancel").addEventListener("click", function () {
      if (mkdirBox) mkdirBox.hidden = true;
    });

    document.getElementById("picker-mkdir-confirm").addEventListener("click", function () {
      var name = (mkdirInput.value || "").trim();
      if (!name || !currentData) return;
      var body = new URLSearchParams();
      body.set("parent", currentData.current);
      body.set("name", name);
      fetch("/picker/mkdir", { method: "POST", body: body, credentials: "same-origin" })
        .then(function (r) { return r.json(); })
        .then(function (data) {
          if (data.error) { alert(data.error); return; }
          currentData = data;
          selectedPath = data.current;
          selDisplay.innerHTML = "Selected: <b>" + selectedPath + "</b>";
          mkdirBox.hidden = true;
          renderCrumbs(data.breadcrumbs);
          renderList();
        })
        .catch(function () {});
    });

    mkdirInput.addEventListener("keydown", function (e) {
      if (e.key === "Enter") {
        e.preventDefault();
        document.getElementById("picker-mkdir-confirm").click();
      } else if (e.key === "Escape") {
        mkdirBox.hidden = true;
      }
    });

    document.getElementById("picker-btn-cancel").addEventListener("click", function () {
      dlg.close();
    });

    document.getElementById("picker-btn-select").addEventListener("click", function () {
      if (targetInput && selectedPath) {
        targetInput.value = selectedPath;
        targetInput.dispatchEvent(new Event("change", { bubbles: true }));
        targetInput.dispatchEvent(new Event("input", { bubbles: true }));
      }
      dlg.close();
    });

    document.addEventListener("click", function (e) {
      var btn = e.target.closest("[data-pick-dir], [data-pick-file]");
      if (!btn) return;
      e.preventDefault();
      var targetSel = btn.getAttribute("data-pick-dir") || btn.getAttribute("data-pick-file");
      var form = btn.closest("form") || document;
      targetInput = form.querySelector(targetSel) || document.querySelector(targetSel);
      pickerMode = btn.hasAttribute("data-pick-file") ? "file" : "dir";

      var initialPath = (targetInput && targetInput.value) || "";

      // Native desktop picker if available via Wails or hybrid runtime
      if (window.go && window.go.main && window.go.main.App) {
        var promise = pickerMode === "dir" ?
          window.go.main.App.PickDirectory("Select Directory", initialPath) :
          window.go.main.App.PickFile("Select File", initialPath);
        if (promise && promise.then) {
          promise.then(function (res) {
            if (res && targetInput) {
              targetInput.value = res;
              targetInput.dispatchEvent(new Event("change", { bubbles: true }));
            }
          });
          return;
        }
      }

      dlg.showModal();
      loadPath(initialPath);
    });
  })();
})();
