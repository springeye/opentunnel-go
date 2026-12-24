// opentunnel-go admin console page scripts (M7, M10):
// copy buttons, form loading feedback, confirmations, toasts, the
// certificate flow's progress poller, the jobs auto-refresh, the log
// viewer's incremental tail, and the live monitor's rolling chart.
// No libraries, no build step; strings come from window.ADMIN_I18N.
(function () {
  "use strict";

  var T = window.ADMIN_I18N || {};

  function tr(key) { return T[key] || key; }

  // --- toasts: every write answers with a green toast or a red one
  function toast(message, kind) {
    var box = document.getElementById("toasts");
    if (!box) return;
    var el = document.createElement("div");
    el.className = "toast " + (kind || "ok");
    el.setAttribute("role", "status");
    el.textContent = message;
    box.appendChild(el);
    setTimeout(function () { el.classList.add("gone"); }, 3600);
    setTimeout(function () { el.remove(); }, 4000);
  }
  window.adminToast = toast;

  // --- buttons: loading state (disabled + spinner text) on submit
  function setLoading(form) {
    var btn = form.querySelector("button[type=submit]");
    if (!btn || btn.disabled) return false;
    btn.disabled = true;
    btn.dataset.original = btn.textContent;
    btn.textContent = tr("btn_working");
    btn.classList.add("loading");
    return true;
  }

  document.querySelectorAll("form").forEach(function (form) {
    form.addEventListener("submit", function (ev) {
      // Confirmations first (destructive forms carry data-confirm).
      var ask = form.getAttribute("data-confirm");
      if (ask && !window.confirm(ask)) {
        ev.preventDefault();
        return;
      }
      // Renew goes through fetch so the button can show progress.
      if (form.hasAttribute("data-renew") || form.hasAttribute("data-reissue")) {
        ev.preventDefault();
        if (!setLoading(form)) return;
        var okMsg = form.hasAttribute("data-renew") ? tr("js_renew_ok") : tr("js_reissue_ok");
        var body = new URLSearchParams(new FormData(form));
        fetch(form.action, {
          method: "POST",
          body: body,
          headers: { "Content-Type": "application/x-www-form-urlencoded" }
        }).then(function (resp) {
          // Fetch follows the 303 to /settings?reissue=… automatically;
          // a final 200 means the reissue was accepted (the follow-up
          // page carries pending/error alerts for the non-303 cases).
          if (resp.ok || resp.status === 303) {
            var msg = okMsg;
            if (form.hasAttribute("data-reissue") && /reissue=forced/.test(resp.url)) {
              msg = tr("js_reissue_forced");
            }
            toast(msg, "ok");
            setTimeout(function () { window.location.reload(); }, 700);
            return;
          }
          throw new Error("status " + resp.status);
        }).catch(function () {
          toast(tr("js_renew_err"), "bad");
          var btn = form.querySelector("button[type=submit]");
          if (btn) {
            btn.disabled = false;
            btn.textContent = btn.dataset.original;
            btn.classList.remove("loading");
          }
        });
        return;
      }
      setLoading(form);
    });
  });

  // Copy buttons (one-time tunnel token).
  document.querySelectorAll(".copy-btn").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var el = document.getElementById(btn.dataset.copy);
      if (!el) return;
      (navigator.clipboard ? navigator.clipboard.writeText(el.textContent)
        : Promise.reject()).then(function () {
          btn.textContent = tr("js_copied");
          setTimeout(function () { btn.textContent = tr("js_copy"); }, 1500);
        }).catch(function () {
          var range = document.createRange();
          range.selectNodeContents(el);
          var sel = window.getSelection();
          sel.removeAllRanges(); sel.addRange(range);
        });
    });
  });

  // --- setup apply progress: poll /setup/status/json every 2s and
  // move the timeline along. Terminal states come from the JSON's
  // server-computed phase alone: "ready" is a stored certificate,
  // "failed" a gave-up server job, "issuing" keeps polling. A 404 or
  // network error is NEVER success: it shows a neutral refresh note.
  var progress = document.getElementById("progress");
  if (progress && window.SETUP_PROGRESS) {
    var phases = ["saved", "restarting", "issuing", "ready"];
    var detail = document.getElementById("progress-detail");
    var actions = document.getElementById("progress-actions");
    var reconnect = document.getElementById("reconnect");
    var misses = 0;
    var stopped = false;

    function errText(data) {
      return data && data.last_error ? tr("th_last_error") + ": " + data.last_error : "";
    }

    function retryIn(data) {
      if (!data || !data.next_retry_at) return "";
      var ms = data.next_retry_at - Date.now();
      if (ms <= 0) return tr("next_retry_n").replace("%s", "<1m");
      var s = Math.round(ms / 1000);
      if (s < 90) return tr("next_retry_n").replace("%s", s + "s");
      return tr("next_retry_n").replace("%s", Math.round(s / 60) + "m");
    }

    function render(phase, data) {
      var failed = phase === "failed";
      var upto = phases.indexOf(phase === "ready" ? "ready" : "issuing");
      if (phase === "restarting") upto = 1;
      progress.querySelectorAll(".step").forEach(function (li) {
        var at = phases.indexOf(li.dataset.phase);
        li.classList.remove("done", "current", "failed");
        if (li.dataset.phase === "saved") li.classList.add("done");
        else if (at < upto) li.classList.add("done");
        else if (at === upto) li.classList.add(failed ? "failed" : "current");
      });
      detail.textContent = "";
      actions.textContent = "";
      var staging = data && data.directory === "staging";
      if (staging) {
        var badge = document.createElement("span");
        badge.className = "badge warn";
        badge.textContent = tr("badge_staging");
        detail.appendChild(badge);
        detail.appendChild(document.createTextNode(" "));
      }
      var cause = errText(data);
      if (phase === "ready") {
        var link = document.createElement("a");
        link.href = "/login";
        link.className = "button";
        link.textContent = tr("status_sign_in");
        actions.appendChild(link);
      } else if (failed) {
        detail.appendChild(document.createTextNode(tr("phase_failed") + (cause ? " — " + cause : "")));
        var hint = document.createElement("p");
        hint.className = "empty";
        hint.textContent = tr("failed_restart_hint");
        actions.appendChild(hint);
        var retry = document.createElement("button");
        retry.type = "button";
        retry.className = "button";
        retry.textContent = tr("retry");
        retry.addEventListener("click", function () { window.location.reload(); });
        actions.appendChild(retry);
        stopped = true; // terminal: no further polling
      } else if (phase === "issuing") {
        var line = tr("phase_issuing") + (cause ? " — " + cause : "");
        var when = retryIn(data);
        if (when) line += " (" + when + ")";
        detail.appendChild(document.createTextNode(line));
      }
    }

    function poll() {
      if (stopped) return;
      fetch(window.SETUP_PROGRESS).then(function (r) {
        if (!r.ok) throw new Error("status " + r.status);
        return r.json();
      }).then(function (data) {
        reconnect.hidden = true;
        misses = 0;
        render(data.phase, data);
        if (data.phase === "issuing") setTimeout(poll, 2000);
        else if (data.phase === "ready") toast(tr("js_saved"), "ok");
      }).catch(function (err) {
        // A 404 means the public status endpoint is closed (the marker
        // was retired after a sign-in): it is NOT completion. Say so
        // neutrally and stop — never report success from a missing
        // answer. Any other failure is the restart gap: keep trying.
        if (err && err.message === "status 404") {
          stopped = true;
          reconnect.hidden = true;
          detail.textContent = tr("js_setup_refresh");
          return;
        }
        misses++;
        reconnect.hidden = misses < 2;
        if (misses < 30) setTimeout(poll, 2000);
        else detail.textContent = tr("js_setup_refresh");
      });
    }
    poll();
  }

  // --- setup progress log tail: the public (marker-gated) endpoint
  // streams the ring's issuance-related lines; the panel appends them
  // with a fade-in, colors errors red, and follows the bottom while
  // the follow box is checked — scrolling up pauses the follow.
  var setupLog = document.getElementById("setup-log");
  if (setupLog && window.SETUP_LOGS) {
    var logFollow = document.getElementById("log-follow");
    var logLast = 0;
    var logOver = false;

    function appendLogLine(e) {
      if (e.seq <= logLast) return;
      logLast = e.seq;
      var div = document.createElement("div");
      div.className = "log-line log-" + e.level;
      div.textContent = e.time + "  " + e.line;
      setupLog.appendChild(div);
      while (setupLog.children.length > 500) setupLog.removeChild(setupLog.firstChild);
      if (!logFollow || logFollow.checked) setupLog.scrollTop = setupLog.scrollHeight;
    }

    setupLog.addEventListener("scroll", function () {
      if (!logFollow) return;
      var atBottom = setupLog.scrollTop + setupLog.clientHeight >= setupLog.scrollHeight - 24;
      if (!atBottom) logFollow.checked = false;
    });

    function pullSetupLogs() {
      if (logOver) return;
      fetch(window.SETUP_LOGS + "?after=" + logLast).then(function (r) {
        if (r.status === 404) { logOver = true; return null; }
        if (!r.ok) throw new Error("logs " + r.status);
        return r.json();
      }).then(function (data) {
        if (data && data.entries) data.entries.forEach(appendLogLine);
        if (!logOver) setTimeout(pullSetupLogs, data && data.entries && data.entries.length ? 500 : 2000);
      }).catch(function () {
        if (!logOver) setTimeout(pullSetupLogs, 4000); // the restart gap
      });
    }
    pullSetupLogs();
  }

  // --- relative times: every .rel span carries the Unix-ms moment in
  // data-ms (and the exact server-rendered text as the fallback in
  // data-exact). The front end relativizes in the viewer's language
  // and keeps it fresh across the pollers, so a server-rendered
  // timestamp never drifts out of date mid-poll.
  function relUnit(diff) {
    var s = Math.abs(Math.round(diff / 1000));
    var v;
    if (s < 90) return tr("js_rel_s").replace("%s", Math.max(1, s));
    if (s < 3600) { v = Math.max(1, Math.round(s / 60)); return tr("js_rel_m").replace("%s", v); }
    if (s < 86400) { v = Math.round(s / 3600); return tr("js_rel_h").replace("%s", v); }
    v = Math.round(s / 86400);
    return tr("js_rel_d").replace("%s", v);
  }

  function relText(ms) {
    var diff = ms - Date.now();
    if (Math.abs(diff) < 45000) return tr("js_rel_now");
    var unit = relUnit(diff);
    return diff < 0 ? tr("js_rel_ago").replace("%s", unit) : tr("js_rel_in").replace("%s", unit);
  }

  function applyRel(root) {
    (root || document).querySelectorAll(".rel[data-ms]").forEach(function (el) {
      var ms = parseInt(el.getAttribute("data-ms"), 10);
      if (!ms) return;
      el.textContent = relText(ms);
      var exact = el.getAttribute("data-exact");
      if (exact) el.title = exact;
    });
  }
  window.adminApplyRel = applyRel;
  applyRel();
  setInterval(function () { applyRel(); }, 30000);

  // --- jobs page: refresh the tbody every 3s while the page is open
  // (terminal jobs keep showing), preserving the expanded rows (keyed
  // by certificate ID) and re-relativizing the fresh timestamps.
  var jobsTable = document.getElementById("jobs-table");
  if (jobsTable && jobsTable.getAttribute("data-autorefresh")) {
    var every = parseInt(jobsTable.getAttribute("data-autorefresh"), 10) || 3000;
    var expanded = {};
    // Remember what was expanded before the first swap, too.
    jobsTable.querySelectorAll("tr.job-detail.open").forEach(function (row) {
      expanded[row.getAttribute("data-cert-for")] = true;
    });
    jobsTable.addEventListener("click", function (ev) {
      var main = ev.target.closest("tr.job-row");
      if (!main) return;
      var id = main.getAttribute("data-cert");
      var detail = jobsTable.querySelector('tr.job-detail[data-cert-for="' + id + '"]');
      if (!detail) return;
      detail.classList.toggle("open");
      expanded[id] = detail.classList.contains("open");
    });
    setInterval(function () {
      fetch("/jobs/rows").then(function (r) {
        if (!r.ok) throw new Error("status " + r.status);
        return r.text();
      }).then(function (html) {
        var fresh = document.createElement("tbody");
        fresh.innerHTML = html;
        // Carry the expansion state over to the fresh rows.
        fresh.querySelectorAll("tr.job-detail").forEach(function (row) {
          if (expanded[row.getAttribute("data-cert-for")]) row.classList.add("open");
        });
        jobsTable.querySelector("tbody").innerHTML = fresh.innerHTML;
        applyRel(jobsTable);
      }).catch(function () { /* transient; the next tick retries */ });
    }, every);
  }

  // --- settings page: poll the certificate status fragment every 3s
  // until the certificate reaches its final state (issued and the
  // expiry is stored) — the reissue button's page reload restarts the
  // poll, so a fresh reissue is followed without a manual refresh.
  var certBox = document.getElementById("cert-status");
  if (certBox && certBox.getAttribute("data-cert-state") !== "ready") {
    var certTimer = setInterval(function () {
      var box = document.getElementById("cert-status");
      if (!box) { clearInterval(certTimer); return; }
      fetch("/settings/status/fragment").then(function (r) {
        if (!r.ok) throw new Error("status " + r.status);
        return r.text();
      }).then(function (html) {
        var fresh = document.createElement("div");
        fresh.innerHTML = html;
        var next = fresh.firstElementChild;
        if (!next) return;
        box.outerHTML = next.outerHTML;
        if (next.getAttribute("data-cert-state") === "ready") {
          clearInterval(certTimer);
          toast(tr("cert_state_ready"), "ok");
        }
      }).catch(function () { /* transient; the next tick retries */ });
    }, 3000);
  }

  // --- settings update check: POST through fetch and render the
  // JSON result next to the button (up to date / new version link /
  // failure). Best effort by design.
  var updateForm = document.querySelector("form[data-update-check]");
  if (updateForm) {
    var resultBox = document.getElementById("update-result");
    updateForm.addEventListener("submit", function (ev) {
      ev.preventDefault();
      if (!setLoading(updateForm)) return;
      var body = new URLSearchParams(new FormData(updateForm));
      fetch("/settings/update-check", {
        method: "POST",
        body: body,
        headers: { "Content-Type": "application/x-www-form-urlencoded" }
      }).then(function (resp) {
        if (!resp.ok) throw new Error("status " + resp.status);
        return resp.json();
      }).then(function (data) {
        var btn = updateForm.querySelector("button[type=submit]");
        if (btn) {
          btn.disabled = false;
          btn.textContent = btn.dataset.original;
          btn.classList.remove("loading");
        }
        resultBox.textContent = "";
        if (data.error) {
          resultBox.textContent = tr("js_update_check_failed");
          return;
        }
        if (data.upToDate) {
          resultBox.textContent = tr("js_up_to_date");
          return;
        }
        resultBox.textContent = tr("js_update_available").replace("%s", data.latest);
        if (data.releaseURL) {
          var a = document.createElement("a");
          a.href = data.releaseURL;
          a.target = "_blank";
          a.rel = "noreferrer";
          a.textContent = "↗";
          resultBox.appendChild(document.createTextNode(" "));
          resultBox.appendChild(a);
        }
      }).catch(function () {
        resultBox.textContent = tr("js_update_check_failed");
        var btn = updateForm.querySelector("button[type=submit]");
        if (btn) {
          btn.disabled = false;
          btn.textContent = btn.dataset.original;
          btn.classList.remove("loading");
        }
      });
    });
  }

  // Log viewer: poll /logs/tail?after=<lastSeq> while "follow" is on.
  var logBody = document.getElementById("log-body");
  if (logBody) {
    var params = new URLSearchParams(window.location.search);
    var level = params.get("level") || "";
    var last = 0;
    logBody.querySelectorAll("tr td:first-child").forEach(function (td) {
      var n = parseInt(td.textContent, 10);
      if (n > last) last = n;
    });
    setInterval(function () {
      if (!document.getElementById("follow").checked) return;
      var q = new URLSearchParams({ after: String(last) });
      if (level) q.set("level", level);
      fetch("/logs/tail?" + q).then(function (r) { return r.json(); }).then(function (data) {
        (data.entries || []).forEach(function (e) {
          if (e.seq <= last) return;
          last = e.seq;
          var tr = document.createElement("tr");
          tr.className = "log-" + e.level;
          [e.seq, e.time, e.level, e.msg + (e.attrs ? " " + e.attrs : "")].forEach(function (v) {
            var td = document.createElement("td");
            td.textContent = v;
            tr.appendChild(td);
          });
          logBody.appendChild(tr);
        });
        // Keep the DOM bounded like the ring itself.
        while (logBody.children.length > 1000) logBody.removeChild(logBody.firstChild);
        if (data.entries && data.entries.length) window.scrollTo(0, document.body.scrollHeight);
      }).catch(function () { /* transient; the next tick retries */ });
    }, 2000);
  }

  // Live monitor: rolling chart of active connections and bytes/s.
  var chart = document.getElementById("chart");
  if (!chart) return;
  var ctx = chart.getContext("2d");
  var N = 120;
  var conns = [], rate = [];
  var prevIn = null, prevOut = null, prevAt = null;

  function stat(id, v) { document.getElementById(id).textContent = v; }

  function draw() {
    var w = chart.width, h = chart.height, pad = 24;
    ctx.clearRect(0, 0, w, h);
    var series = [
      { data: conns, color: "#4da3ff" },
      { data: rate, color: "#38c172" }
    ];
    var max = 1;
    series.forEach(function (s) {
      s.data.forEach(function (v) { if (v > max) max = v; });
    });
    // Gridlines.
    ctx.strokeStyle = "#2a3450";
    ctx.fillStyle = "#8b96ad";
    ctx.font = "11px system-ui";
    ctx.lineWidth = 1;
    for (var g = 0; g <= 4; g++) {
      var y = pad + (h - 2 * pad) * g / 4;
      ctx.beginPath(); ctx.moveTo(pad, y); ctx.lineTo(w - pad, y); ctx.stroke();
      var label = Math.round(max * (4 - g) / 4).toString();
      if (g === 4) label = "0";
      ctx.fillText(label, 2, y + 4);
    }
    // Lines.
    series.forEach(function (s) {
      ctx.strokeStyle = s.color;
      ctx.lineWidth = 2;
      ctx.beginPath();
      for (var i = 0; i < s.data.length; i++) {
        var x = pad + (w - 2 * pad) * i / (N - 1);
        var y = h - pad - (h - 2 * pad) * s.data[i] / max;
        if (i === 0) ctx.moveTo(x, y); else ctx.lineTo(x, y);
      }
      ctx.stroke();
    });
  }

  function fetchStats() {
    fetch("/live/stats").then(function (r) { return r.json(); }).then(function (s) {
      var now = Date.now();
      var bps = 0;
      if (prevIn !== null && prevAt !== null && now > prevAt) {
        bps = Math.max(0, (s.bytes.in - prevIn) + (s.bytes.out - prevOut)) * 1000 / (now - prevAt);
      }
      prevIn = s.bytes.in; prevOut = s.bytes.out; prevAt = now;
      conns.push(s.connections.active);
      rate.push(bps);
      if (conns.length > N) conns.shift();
      if (rate.length > N) rate.shift();
      draw();
      stat("stat-online", s.tunnels_online);
      stat("stat-bridges", s.bridges);
      stat("stat-active", s.connections.active);
      stat("stat-pending", s.jobs.pending);
      stat("c-bin", s.bytes.in);
      stat("c-bout", s.bytes.out);
      stat("c-open", s.connections.total_opened);
      stat("c-close", s.connections.total_closed);
      stat("c-io", s.resets.client_io);
      stat("c-stall", s.resets.visitor_stall);
      stat("c-idle", s.resets.idle);
      stat("c-backlog", s.resets.backlog);
      stat("c-rate", s.rate_limited_events);
      stat("c-jobs", s.jobs.done + " / " + s.jobs.failed);
    }).catch(function () { /* transient */ });
  }
  fetchStats();
  setInterval(fetchStats, 1000);
})();
