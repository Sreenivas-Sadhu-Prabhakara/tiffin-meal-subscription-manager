/* The customer's pause page. The secret in the URL is the only key; the page
   shows a first name, the plan, the next plan days and the pauses, nothing more. */
(function () {
  "use strict";
  var token = location.pathname.split("/").filter(Boolean).pop() || "";
  var base = "/api/self/" + encodeURIComponent(token);
  var DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  var state = null;

  function $(id) { return document.getElementById(id); }
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function day(iso) {
    var p = iso.split("-");
    var d = new Date(Date.UTC(+p[0], +p[1] - 1, +p[2]));
    return DAYS[d.getUTCDay()] + " " + (+p[2]) + "/" + (+p[1]);
  }
  function flash(msg, bad) {
    var f = $("flash");
    f.textContent = msg; f.hidden = false;
    f.setAttribute("data-level", bad ? "bad" : "ok");
  }
  function call(method, path, body) {
    var opt = { method: method, headers: {} };
    if (body) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
    return fetch(path, opt).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) {
        if (!r.ok) throw new Error(d.error || "Something went wrong (" + r.status + ").");
        return d;
      });
    });
  }

  var LABEL = { "": ["delivering", "ok"], "paused": ["paused", "warn"], "pack used up": ["pack finished", "bad"], "kitchen holiday": ["kitchen closed", ""], "not started": ["not started", ""], "ended": ["ended", ""] };

  function render(s) {
    state = s;
    $("kitchen").textContent = s.kitchen || "Your tiffin";
    $("hello").textContent = "Hello " + s.name + " · " + s.plan;
    $("rule").textContent = "Changes must reach the kitchen " + s.cutoffRule + ". The first day you can still change is " + day(s.firstOpen) + ".";
    $("call").textContent = s.kitchenPhone ? "Kitchen: " + s.kitchenPhone : "";
    if (s.basis === "pack") {
      $("pack-line").hidden = false;
      $("pack-line").textContent = s.mealsLeft + " paid meal-days left. " + (s.packEnd ? "Your last delivery is " + day(s.packEnd) + "; a pause moves it later." : "Your last day is set once you resume.");
    }
    if (s.maxPauseDays) {
      $("cap-line").hidden = false;
      $("cap-line").textContent = "Your plan allows up to " + s.maxPauseDays + " paused days a month.";
    }
    var days = $("days");
    days.textContent = "";
    s.days.forEach(function (d) {
      var l = LABEL[d.reason] || [d.reason, ""];
      days.appendChild(el("span", "chip " + l[1], day(d.date) + " · " + l[0]));
    });
    var list = $("pauses");
    list.textContent = "";
    if (!s.pauses.length) list.appendChild(el("li", "empty", "No pauses."));
    s.pauses.forEach(function (p) {
      var li = el("li");
      li.appendChild(el("span", null, p.to ? (p.from === p.to ? "Skip " + day(p.from) : day(p.from) + " to " + day(p.to)) : "From " + day(p.from) + " until you resume"));
      var b = el("button", "btn ghost small", p.from >= s.firstOpen ? "Cancel" : "Resume from " + day(s.firstOpen));
      b.type = "button";
      b.addEventListener("click", function () {
        call("POST", base + "/resume", { pauseId: p.id }).then(done).catch(function (e) { flash(e.message, true); });
      });
      li.appendChild(b);
      list.appendChild(li);
    });
    if (!$("from").value) $("from").value = s.firstOpen;
    $("from").min = s.firstOpen;
    $("to").min = s.firstOpen;
    $("cal-card").hidden = false;
    $("pause-card").hidden = false;
  }

  function done(d) { render(d.state); flash(d.message); }

  $("pause-form").addEventListener("submit", function (e) {
    e.preventDefault();
    call("POST", base + "/pause", { from: $("from").value, to: $("to").value })
      .then(function (d) { $("to").value = ""; done(d); })
      .catch(function (e2) { flash(e2.message, true); });
  });

  call("GET", base).then(render).catch(function (e) { flash(e.message, true); });
})();
