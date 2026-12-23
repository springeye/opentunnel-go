// opentunnel-go admin console page scripts (M7): copy buttons, the
// log viewer's incremental tail, and the live monitor's rolling chart.
// No libraries, no build step.
(function () {
  "use strict";

  // Copy buttons (one-time tunnel token).
  document.querySelectorAll(".copy-btn").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var el = document.getElementById(btn.dataset.copy);
      if (!el) return;
      (navigator.clipboard ? navigator.clipboard.writeText(el.textContent)
        : Promise.reject()).then(function () {
          btn.textContent = "Copied!";
          setTimeout(function () { btn.textContent = "Copy"; }, 1500);
        }).catch(function () {
          var range = document.createRange();
          range.selectNodeContents(el);
          var sel = window.getSelection();
          sel.removeAllRanges(); sel.addRange(range);
        });
    });
  });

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
