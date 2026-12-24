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
      if (form.hasAttribute("data-renew")) {
        ev.preventDefault();
        if (!setLoading(form)) return;
        var body = new URLSearchParams(new FormData(form));
        fetch(form.action, {
          method: "POST",
          body: body,
          headers: { "Content-Type": "application/x-www-form-urlencoded" }
        }).then(function (resp) {
          if (resp.ok || resp.status === 303) {
            toast(tr("js_renew_ok"), "ok");
            setTimeout(function () { window.location.reload(); }, 700);
          } else {
            throw new Error("status " + resp.status);
          }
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
  // move the timeline along; a network failure or 5xx (the restart
  // breaks the connection) shows a reconnecting note, while a 404
  // means the server cleared the marker — the wizard is done.
  var progress = document.getElementById("progress");
  if (progress && window.SETUP_PROGRESS) {
    var phases = ["saved", "restarting", "issuing", "ready"];
    var detail = document.getElementById("progress-detail");
    var actions = document.getElementById("progress-actions");
    var reconnect = document.getElementById("reconnect");
    var misses = 0;

    function render(phase, data) {
      var failed = phase === "failed";
      var upto = failed ? 3 : phases.indexOf(phase === "ready" ? "ready" : phase);
      if (phase === "issuing") upto = 2;
      progress.querySelectorAll(".step").forEach(function (li) {
        var at = phases.indexOf(li.dataset.phase);
        li.classList.remove("done", "current", "failed");
        if (at < upto) li.classList.add("done");
        else if (at === upto) li.classList.add(failed ? "failed" : "current");
        if (li.dataset.phase === "saved") li.classList.add("done");
      });
      detail.textContent = "";
      actions.textContent = "";
      if (phase === "ready") {
        detail.textContent = "";
        var link = document.createElement("a");
        link.href = "/login";
        link.className = "button";
        link.textContent = tr("status_sign_in");
        actions.appendChild(link);
      } else if (failed) {
        detail.textContent = tr("phase_failed");
      } else if (phase === "issuing") {
        detail.textContent = tr("phase_issuing");
      }
    }

    function poll() {
      fetch(window.SETUP_PROGRESS).then(function (r) {
        // A 404 is the completion signal, not a disconnect: the
        // server clears the public status marker once the certificate
        // is ready, and the JSON endpoint (and the page) then 404 by
        // design. Never treat it as "connection lost".
        if (r.status === 404) return { phase: "ready", done: true };
        if (!r.ok) throw new Error("status " + r.status);
        return r.json();
      }).then(function (data) {
        if (!data) return; // polling stopped
        reconnect.hidden = true;
        misses = 0;
        // All issuance work finished and nothing is pending, but the
        // certificate never landed: the issuance gave up — a terminal
        // failure, not an ongoing issue.
        var phase = data.phase;
        if (phase === "issuing" && data.pending <= 0 && data.failed > 0) phase = "failed";
        render(phase, data);
        if (data.done) return; // completion via cleared marker: stop polling
        if (phase === "issuing" && data.pending > 0) {
          detail.textContent = (T.pending_jobs_n || "%d job(s) pending").replace("%d", data.pending);
        }
        if (phase === "issuing") setTimeout(poll, 2000);
        else if (phase === "ready") toast(tr("js_saved"), "ok");
      }).catch(function () {
        // The server restarts under us: the endpoint drops for a few
        // seconds. Keep trying; tell the visitor why it is silent.
        misses++;
        reconnect.hidden = misses < 2;
        if (misses < 30) setTimeout(poll, 2000);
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

  // --- jobs page: auto-refresh the tbody while anything is pending
  var jobsTable = document.getElementById("jobs-table");
  if (jobsTable && jobsTable.getAttribute("data-autorefresh")) {
    var every = parseInt(jobsTable.getAttribute("data-autorefresh"), 10) || 3000;
    setInterval(function () {
      fetch("/jobs/rows").then(function (r) {
        if (!r.ok) throw new Error("status " + r.status);
        return r.text();
      }).then(function (html) {
        jobsTable.querySelector("tbody").innerHTML = html;
      }).catch(function () { /* transient; the next tick retries */ });
    }, every);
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
