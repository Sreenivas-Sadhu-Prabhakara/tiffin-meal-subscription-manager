/* Tiffin & Meal-Subscription Manager — the owner's screen. Talks only to the
   local /api on the same origin. Money arrives and leaves as integer minor
   units or as typed decimal text; it is never divided in floating point here. */
(function () {
  "use strict";

  var state = null;
  var DAY_NAMES = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

  // ---------- small helpers ----------
  function $(id) { return document.getElementById(id); }

  function el(tag, attrs) {
    var node = document.createElement(tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (k) {
        if (k === "text") node.textContent = attrs[k];
        else if (k === "class") node.className = attrs[k];
        else if (k.slice(0, 2) === "on") node.addEventListener(k.slice(2), attrs[k]);
        else if (attrs[k] !== false && attrs[k] != null) node.setAttribute(k, attrs[k]);
      });
    }
    for (var i = 2; i < arguments.length; i++) {
      var c = arguments[i];
      if (c == null) continue;
      node.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
    }
    return node;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); return node; }

  function api(method, path, body) {
    var options = { method: method, headers: {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      return response.json().catch(function () { return {}; }).then(function (data) {
        if (!response.ok) throw new Error(data.error || ("request failed: " + response.status));
        return data;
      });
    });
  }

  function flash(message, level) {
    var f = $("flash");
    f.textContent = message;
    f.setAttribute("data-level", level || "ok");
    f.hidden = false;
  }

  function fail(err) { flash(err.message, "bad"); }

  // money is integer minor units; split with integer arithmetic only.
  function money(minor) {
    var sym = state && state.currency === "PHP" ? "₱" : "₹";
    var abs = Math.abs(minor);
    var whole = Math.floor(abs / 100).toLocaleString(state && state.currency === "PHP" ? "en-PH" : "en-IN");
    return (minor < 0 ? "-" : "") + sym + whole + "." + String(abs % 100).padStart(2, "0");
  }
  function moneyInput(minor) { return Math.floor(minor / 100) + "." + String(minor % 100).padStart(2, "0"); }

  function shortDay(iso) {
    var p = iso.split("-");
    var d = new Date(Date.UTC(+p[0], +p[1] - 1, +p[2]));
    return DAY_NAMES[d.getUTCDay()] + " " + (+p[2]);
  }
  function addDays(iso, n) {
    var p = iso.split("-");
    var d = new Date(Date.UTC(+p[0], +p[1] - 1, +p[2] + n));
    return d.toISOString().slice(0, 10);
  }

  var REASON = {
    "": ["delivering", "ok"], "paused": ["paused", "warn"], "pack used up": ["pack used up", "bad"],
    "kitchen holiday": ["holiday", ""], "not a plan day": ["no delivery", ""], "not started": ["not started", ""], "ended": ["ended", ""]
  };
  function chip(reason, label) {
    var r = REASON[reason] || [reason, ""];
    return el("span", { class: "chip " + r[1], text: label || r[0] });
  }

  function apply(data) {
    if (data && data.state) state = data.state;
    renderAll();
    if (data && data.result && data.result.message) flash(data.result.message, data.result.moved ? "bad" : "ok");
    return data;
  }

  function reload() { return api("GET", "api/state").then(function (s) { state = s; renderAll(); }); }

  // ---------- tabs ----------
  document.querySelectorAll("[data-tab]").forEach(function (b) {
    b.addEventListener("click", function () { showTab(b.getAttribute("data-tab")); });
  });
  function showTab(name) {
    document.querySelectorAll("[data-tab]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-tab") === name));
    });
    document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + name; });
    if (name === "roster") loadRoster();
    if (name === "bills") loadDrafts();
  }

  // ---------- render ----------
  function renderAll() {
    $("data-file").textContent = state.dataFile;
    $("kitchen-name").textContent = state.business.name || "Tiffin & meal-subscription manager";
    $("cutoff-line").textContent = "Cut-off: changes " + state.cutoffRule + "; the first day that can still change is " + shortDay(state.firstOpen) + ".";
    renderPlans();
    renderSubs();
    renderPauseSection();
    renderInvoices();
    fillSettings();
  }

  // ---------- roster ----------
  function loadRoster() {
    var date = $("roster-date").value || (state && state.firstOpen) || "";
    $("roster-date").value = date;
    $("roster-csv").setAttribute("href", "api/roster.csv?date=" + encodeURIComponent(date));
    api("GET", "api/roster?date=" + encodeURIComponent(date)).then(renderRoster).catch(fail);
  }

  function renderRoster(r) {
    $("roster-holiday").hidden = !r.holiday;
    var counts = clear($("kitchen-counts"));
    counts.appendChild(el("div", { class: "c" }, el("div", { class: "n", text: String(r.drops) }), el("div", { class: "l", text: "drops" })));
    r.kitchen.forEach(function (k) {
      counts.appendChild(el("div", { class: "c" }, el("div", { class: "n", text: String(k.count) }), el("div", { class: "l", text: k.slot + " to cook" })));
    });
    var routes = clear($("routes"));
    if (!r.routes.length) routes.appendChild(el("p", { class: "empty", text: "Nothing goes out on " + r.date + "." }));
    r.routes.forEach(function (rt) {
      var body = el("tbody");
      rt.drops.forEach(function (d) {
        body.appendChild(el("tr", null,
          el("td", { class: "num", text: String(d.stop) }),
          el("td", null, d.customer, el("span", { class: "small", text: d.phone })),
          el("td", { class: "addr", text: d.address }),
          el("td", { text: d.slots.join(" + ") }),
          el("td", { class: "num", text: String(d.qty) }),
          el("td", { text: d.notes })));
      });
      routes.appendChild(el("div", { class: "route" },
        el("h3", null, rt.name, el("span", { class: "tag", text: rt.drops.length + " drops · " + rt.tiffins + " tiffins" })),
        el("div", { class: "tablewrap" }, el("table", { class: "breakdown" },
          el("thead", null, el("tr", null, el("th", { class: "num", text: "Stop" }), el("th", { text: "Customer" }), el("th", { text: "Address" }), el("th", { text: "Meals" }), el("th", { class: "num", text: "Qty" }), el("th", { text: "Notes" }))),
          body))));
    });
    var held = clear($("held"));
    if (r.held.length) {
      held.appendChild(el("h3", { class: "sub", text: "Not going out today" }));
      var ul = el("ul", { class: "pauses" });
      r.held.forEach(function (h) { ul.appendChild(el("li", null, h.customer + " · " + h.route, chip(h.reason))); });
      held.appendChild(ul);
    }
  }

  $("roster-date").addEventListener("change", loadRoster);
  $("roster-prev").addEventListener("click", function () { $("roster-date").value = addDays($("roster-date").value, -1); loadRoster(); });
  $("roster-next").addEventListener("click", function () { $("roster-date").value = addDays($("roster-date").value, 1); loadRoster(); });
  $("roster-print").addEventListener("click", function () { window.print(); });

  // ---------- plans ----------
  var daysBox = $("plan-days");
  DAY_NAMES.forEach(function (n, i) {
    daysBox.appendChild(el("label", { class: "check" }, el("input", { type: "checkbox", value: String(i), checked: i !== 0 ? "checked" : false }), " " + n));
  });

  function renderPlans() {
    var body = clear($("plans-table").querySelector("tbody"));
    state.plans.forEach(function (p) {
      var days = DAY_NAMES.filter(function (_, i) { return p.days[i]; }).join(" ");
      body.appendChild(el("tr", null,
        el("td", { text: p.name }), el("td", { text: p.slots.join(" + ") }), el("td", { text: days }),
        el("td", { text: p.basis === "pack" ? "pack of " + p.packDays : "monthly" }),
        el("td", { class: "num", text: money(p.price) }),
        el("td", { class: "num", text: p.maxPauseDays ? p.maxPauseDays + " d/mo" : "—" }),
        el("td", { class: "actions" },
          el("button", { class: "btn ghost small", type: "button", text: "Edit", onclick: function () { editPlan(p); } }),
          el("button", { class: "btn ghost small danger", type: "button", text: "Delete", onclick: function () { deletePlan(p); } }))));
    });
    var select = $("sub-plan"), keep = select.value;
    clear(select);
    state.plans.forEach(function (p) { select.appendChild(el("option", { value: p.id, text: p.name })); });
    if (keep) select.value = keep;
  }

  function editPlan(p) {
    $("plan-form-title").textContent = "Edit plan";
    $("plan-id").value = p.id;
    $("plan-name").value = p.name;
    $("plan-slots").querySelectorAll("input").forEach(function (c) { c.checked = p.slots.indexOf(c.value) >= 0; });
    daysBox.querySelectorAll("input").forEach(function (c) { c.checked = !!p.days[+c.value]; });
    $("plan-basis").value = p.basis;
    $("plan-price").value = moneyInput(p.price);
    $("plan-packdays").value = p.packDays || 26;
    $("plan-maxpause").value = p.maxPauseDays;
    basisChanged();
    $("plan-name").focus();
  }
  function clearPlan() {
    $("plan-form").reset();
    $("plan-id").value = "";
    $("plan-form-title").textContent = "Add a plan";
    daysBox.querySelectorAll("input").forEach(function (c) { c.checked = c.value !== "0"; });
    basisChanged();
  }
  function deletePlan(p) {
    if (!window.confirm("Delete the plan " + p.name + "?")) return;
    api("DELETE", "api/plan?id=" + encodeURIComponent(p.id)).then(apply).then(function () { flash("Plan deleted."); }).catch(fail);
  }
  function basisChanged() {
    var pack = $("plan-basis").value === "pack";
    $("plan-packdays-field").hidden = !pack;
    $("plan-price-hint").textContent = pack ? "for one pack" : "for a full month";
  }
  $("plan-basis").addEventListener("change", basisChanged);
  $("plan-clear").addEventListener("click", clearPlan);
  $("plan-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var days = [false, false, false, false, false, false, false];
    daysBox.querySelectorAll("input").forEach(function (c) { days[+c.value] = c.checked; });
    var slots = [];
    $("plan-slots").querySelectorAll("input").forEach(function (c) { if (c.checked) slots.push(c.value); });
    api("PUT", "api/plan", {
      id: $("plan-id").value, name: $("plan-name").value, slots: slots, days: days,
      basis: $("plan-basis").value, priceText: $("plan-price").value,
      packDays: +$("plan-packdays").value || 0, maxPauseDays: +$("plan-maxpause").value || 0
    }).then(apply).then(function () { clearPlan(); flash("Plan saved."); }).catch(fail);
  });

  // ---------- subscribers ----------
  function subById(id) { return state.subscriptions.filter(function (s) { return s.id === id; })[0]; }

  function renderSubs() {
    var body = clear($("subs-table").querySelector("tbody"));
    $("subs-empty").hidden = state.subscriptions.length > 0;
    state.subscriptions.forEach(function (s) {
      var next = el("td");
      s.next.forEach(function (d) { next.appendChild(chip(d.reason, shortDay(d.date))); });
      var pack = el("td");
      if (s.basis === "pack") {
        pack.appendChild(document.createTextNode(s.mealsLeft + " meals left"));
        pack.appendChild(el("span", { class: "small", text: s.packEnd ? "last day " + s.packEnd : "end open: paused until resumed" }));
        if (s.unbilledPacks) pack.appendChild(el("span", { class: "small", text: s.unbilledPacks + " pack(s) not billed" }));
      } else {
        pack.textContent = "monthly";
      }
      var actions = el("td", { class: "actions" },
        el("button", { class: "btn ghost small", type: "button", text: "Edit", onclick: function () { editSub(s); } }),
        el("button", { class: "btn ghost small", type: "button", text: "Pause", onclick: function () { $("pause-sub").value = s.id; renderPauseSection(); $("pause-from").focus(); } }));
      if (s.basis === "pack") {
        if (s.unbilledPacks) actions.appendChild(el("button", { class: "btn ghost small", type: "button", text: "Bill pack", onclick: function () { packAction("bill", s); } }));
        actions.appendChild(el("button", { class: "btn ghost small", type: "button", text: "Renew", onclick: function () { packAction("renew", s); } }));
      }
      body.appendChild(el("tr", null,
        el("td", null, s.customer, el("span", { class: "small", text: s.phone })),
        el("td", { text: (s.route || "—") + (s.stop ? " #" + s.stop : "") }),
        el("td", { text: s.planName }),
        el("td", { class: "num", text: String(s.qty) }),
        el("td", null, chip(s.today)), next, pack, actions));
    });
    var list = clear($("route-list"));
    state.routes.forEach(function (r) { list.appendChild(el("option", { value: r })); });
  }

  function packAction(kind, s) {
    if (kind === "renew" && !window.confirm("Add and bill one more pack for " + s.customer + "?")) return;
    api("POST", "api/pack/" + kind + "?id=" + encodeURIComponent(s.id)).then(apply).then(function (d) {
      var n = (d.result || []).map(function (i) { return i.number; }).join(", ");
      flash(n ? "Issued " + n + "." : "Nothing to bill.");
    }).catch(fail);
  }

  function editSub(s) {
    $("sub-form-title").textContent = "Edit " + s.customer;
    $("sub-id").value = s.id;
    $("sub-customer").value = s.customer;
    $("sub-phone").value = s.phone;
    $("sub-plan").value = s.planId;
    $("sub-address").value = s.address;
    $("sub-route").value = s.route;
    $("sub-stop").value = s.stop;
    $("sub-qty").value = s.qty;
    $("sub-start").value = s.start;
    $("sub-end").value = s.end;
    $("sub-notes").value = s.notes;
    $("sub-delete").hidden = false;
    $("sub-customer").focus();
  }
  function clearSub() {
    $("sub-form").reset();
    $("sub-id").value = "";
    $("sub-form-title").textContent = "Add a subscriber";
    $("sub-delete").hidden = true;
    $("sub-start").value = state ? state.firstOpen : "";
  }
  $("sub-clear").addEventListener("click", clearSub);
  $("sub-delete").addEventListener("click", function () {
    var id = $("sub-id").value;
    if (!id || !window.confirm("Delete this subscriber? Someone who has been billed should get a last day instead.")) return;
    api("DELETE", "api/subscription?id=" + encodeURIComponent(id)).then(apply).then(function () { clearSub(); flash("Subscriber deleted."); }).catch(fail);
  });
  $("sub-form").addEventListener("submit", function (e) {
    e.preventDefault();
    api("PUT", "api/subscription", {
      id: $("sub-id").value, customer: $("sub-customer").value, phone: $("sub-phone").value,
      address: $("sub-address").value, route: $("sub-route").value, stop: +$("sub-stop").value || 0,
      notes: $("sub-notes").value, planId: $("sub-plan").value, qty: +$("sub-qty").value || 0,
      start: $("sub-start").value, end: $("sub-end").value
    }).then(apply).then(function (d) {
      clearSub();
      flash("Saved " + d.result.customer + ".");
      $("pause-sub").value = d.result.id;
      renderPauseSection();
    }).catch(fail);
  });

  // ---------- pauses ----------
  function renderPauseSection() {
    var select = $("pause-sub"), keep = select.value;
    clear(select);
    state.subscriptions.forEach(function (s) { select.appendChild(el("option", { value: s.id, text: s.customer + (s.route ? " · " + s.route : "") })); });
    if (keep && subById(keep)) select.value = keep;
    var s = subById(select.value);
    var list = clear($("pause-list"));
    $("self-link").value = s ? s.link : "";
    if (!$("pause-from").value) $("pause-from").value = state.firstOpen;
    if (!s) return;
    var shown = s.pauses.filter(function (p) { return !p.to || p.to >= state.today; });
    if (!shown.length) list.appendChild(el("li", { class: "empty", text: "No current or future pauses." }));
    shown.forEach(function (p) {
      var span = p.to ? (p.from === p.to ? "skip " + p.from : p.from + " → " + p.to) : p.from + " → until resumed";
      var future = p.from >= state.firstOpen;
      list.appendChild(el("li", null,
        el("span", null, span + " ", el("span", { class: "chip", text: p.source }), p.note ? " " + p.note : ""),
        el("button", { class: "btn ghost small", type: "button", text: future ? "Cancel" : "Resume " + shortDay(state.firstOpen), onclick: function () { endPause(s, p); } })));
    });
  }
  function endPause(s, p) {
    api("POST", "api/resume", { subId: s.id, pauseId: p.id, resumeOn: "", override: false }).then(apply).catch(fail);
  }
  $("pause-sub").addEventListener("change", renderPauseSection);
  $("pause-form").addEventListener("submit", function (e) {
    e.preventDefault();
    api("POST", "api/pause", {
      subId: $("pause-sub").value, from: $("pause-from").value, to: $("pause-to").value,
      note: $("pause-note").value, override: $("pause-override").checked
    }).then(apply).then(function () {
      $("pause-to").value = ""; $("pause-note").value = ""; $("pause-override").checked = false;
    }).catch(fail);
  });
  $("self-copy").addEventListener("click", function () {
    $("self-link").select();
    if (navigator.clipboard) navigator.clipboard.writeText($("self-link").value).then(function () { flash("Link copied."); }, function () {});
  });
  $("self-rotate").addEventListener("click", function () {
    var id = $("pause-sub").value;
    if (!id || !window.confirm("Make a new link? The old one will stop working.")) return;
    api("POST", "api/subscription/token?id=" + encodeURIComponent(id)).then(apply).then(function () { flash("New link made; the old one no longer works."); }).catch(fail);
  });

  // ---------- bills ----------
  function lastMonth() {
    var p = state.today.split("-");
    var d = new Date(Date.UTC(+p[0], +p[1] - 2, 1));
    return d.toISOString().slice(0, 7);
  }
  function loadDrafts() {
    if (!$("bill-month").value) $("bill-month").value = lastMonth();
    api("GET", "api/bills?month=" + encodeURIComponent($("bill-month").value)).then(function (d) {
      var body = clear($("draft-table").querySelector("tbody"));
      $("draft-empty").hidden = d.drafts.length > 0;
      d.drafts.forEach(function (x) {
        body.appendChild(el("tr", null,
          el("td", { text: x.customer }), el("td", { text: x.planName }),
          el("td", { class: "num", text: String(x.days.scheduled) }), el("td", { class: "num", text: String(x.days.delivered) }),
          el("td", { class: "num", text: String(x.days.paused) }), el("td", { class: "num", text: String(x.days.holidays) }),
          el("td", { class: "num", text: String(x.days.outside) }),
          el("td", { class: "num", text: money(x.subtotal) }), el("td", { class: "num", text: money(x.tax) }),
          el("td", { class: "num", text: money(x.total) }),
          el("td", { text: x.invoiced || "not issued" })));
      });
    }).catch(fail);
  }
  $("bill-month").addEventListener("change", loadDrafts);
  $("bill-run").addEventListener("click", function () {
    var m = $("bill-month").value;
    if (!window.confirm("Issue bills for " + m + "? Its days will be locked against pauses and edits.")) return;
    api("POST", "api/bills/run?month=" + encodeURIComponent(m)).then(apply).then(function (d) {
      flash(d.result.length ? "Issued " + d.result.length + " bill(s)." : "No new bills: every monthly subscriber is already billed for " + m + ".");
      loadDrafts();
    }).catch(fail);
  });

  function renderInvoices() {
    var body = clear($("inv-table").querySelector("tbody"));
    $("inv-empty").hidden = state.invoices.length > 0;
    state.invoices.forEach(function (inv) {
      var paid = inv.paid ? el("span", { class: "chip ok", text: inv.paid.method + " " + inv.paid.on }) : el("span", { class: "chip warn", text: "unpaid" });
      body.appendChild(el("tr", null,
        el("td", { text: inv.number }), el("td", { text: inv.issued }), el("td", { text: inv.customer }),
        el("td", { text: inv.month ? inv.month : "pack " + inv.packNo }),
        el("td", { class: "num", text: money(inv.total) }), el("td", null, paid),
        el("td", { class: "actions" },
          el("button", { class: "btn ghost small", type: "button", text: "View", onclick: function () { showInvoice(inv); } }),
          inv.paid
            ? el("button", { class: "btn ghost small", type: "button", text: "Mark unpaid", onclick: function () { setPaid(inv.number, null); } })
            : el("button", { class: "btn ghost small", type: "button", text: "Record payment", onclick: function () { openPaid(inv); } }))));
    });
  }

  function openPaid(inv) {
    $("paid-form").hidden = false;
    $("paid-number").textContent = inv.number;
    $("paid-on").value = state.today;
    $("paid-method").value = state.currency === "PHP" ? "GCash" : "UPI";
    $("paid-ref").value = "";
    $("paid-on").focus();
  }
  function setPaid(number, paid) {
    return api("PUT", "api/paid", { number: number, paid: paid }).then(apply).then(function () {
      $("paid-form").hidden = true;
      flash(paid ? "Payment recorded on " + number + "." : number + " marked unpaid.");
    }).catch(fail);
  }
  $("paid-cancel").addEventListener("click", function () { $("paid-form").hidden = true; });
  $("paid-form").addEventListener("submit", function (e) {
    e.preventDefault();
    setPaid($("paid-number").textContent, { on: $("paid-on").value, method: $("paid-method").value, ref: $("paid-ref").value });
  });

  function showInvoice(inv) {
    var b = state.business, view = clear($("invoice-view"));
    var lines = el("tbody");
    inv.lines.forEach(function (l) { lines.appendChild(el("tr", null, el("td", { text: l.text }), el("td", { class: "num", text: money(l.amount) }))); });
    if (inv.month && inv.days.delivered < inv.days.scheduled) {
      lines.appendChild(el("tr", { class: "sub" }, el("td", { text: "Not charged: " + inv.days.paused + " paused, " + inv.days.holidays + " kitchen holiday, " + inv.days.outside + " outside the subscription" }), el("td")));
    }
    lines.appendChild(el("tr", { class: "sub" }, el("td", { text: "Subtotal" }), el("td", { class: "num", text: money(inv.subtotal) })));
    if (inv.taxBps) lines.appendChild(el("tr", { class: "sub" }, el("td", { text: inv.taxLabel + " @ " + (inv.taxBps / 100) + "%" }), el("td", { class: "num", text: money(inv.tax) })));
    lines.appendChild(el("tr", { class: "total" }, el("td", { text: "Total" }), el("td", { class: "num", text: money(inv.total) })));
    var pay = el("div", { class: "pay" });
    if (inv.upi) pay.appendChild(el("div", null, "Pay by UPI to " + b.upiId + ": ", el("code", { text: inv.upi })));
    if (inv.currency === "PHP" && b.eWallet) pay.appendChild(el("div", { text: "Pay by e-wallet: " + b.eWallet }));
    if (inv.paid) pay.appendChild(el("div", { text: "Paid " + inv.paid.on + " by " + inv.paid.method + (inv.paid.ref ? " · ref " + inv.paid.ref : "") }));
    view.appendChild(el("header", null,
      el("div", null, el("h3", { text: b.name || "Kitchen" }),
        el("div", { class: "meta", text: [b.address, b.phone].filter(Boolean).join(" · ") }),
        b.foodLicence ? el("div", { class: "meta", text: (inv.currency === "PHP" ? "Sanitary permit / LTO: " : "FSSAI Lic./Reg. No.: ") + b.foodLicence }) : null,
        b.taxId ? el("div", { class: "meta", text: (inv.currency === "PHP" ? "TIN: " : "GSTIN: ") + b.taxId }) : null),
      el("div", null, el("h3", { text: inv.number }), el("div", { class: "meta", text: "Issued " + inv.issued }),
        el("div", { class: "meta", text: "To: " + inv.customer }))));
    view.appendChild(el("table", { class: "breakdown" }, lines));
    view.appendChild(pay);
    view.appendChild(el("p", { class: "disclaimer", text: inv.currency === "PHP"
      ? "Billing statement for your records. This is not a BIR-registered invoice."
      : "Bill for your records. A GST-registered seller should check it carries every particular their tax invoice must." }));
    view.appendChild(el("div", { class: "btnrow" },
      el("button", { class: "btn ghost", type: "button", text: "Print this bill", onclick: function () {
        document.body.classList.add("print-invoice"); window.print(); document.body.classList.remove("print-invoice");
      } })));
    view.hidden = false;
    view.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  // ---------- settings ----------
  var settingsFilled = false;
  function fillSettings() {
    if (settingsFilled) return;
    settingsFilled = true;
    var b = state.business;
    $("biz-name").value = b.name; $("biz-market").value = b.market; $("biz-address").value = b.address;
    $("biz-phone").value = b.phone; $("biz-licence").value = b.foodLicence; $("biz-taxid").value = b.taxId;
    $("biz-cut-days").value = b.cutoffDaysBefore; $("biz-cut-hour").value = b.cutoffHour; $("biz-cut-min").value = b.cutoffMinute;
    $("biz-tax-label").value = b.taxLabel; $("biz-tax").value = moneyInput(b.taxBps).replace(/\.00$/, "");
    $("biz-upi").value = b.upiId; $("biz-wallet").value = b.eWallet;
    $("biz-prefix").value = b.invoicePrefix; $("biz-next").value = b.nextInvoice;
    $("biz-holidays").value = b.holidays.join("\n");
  }
  $("biz-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var holidays = $("biz-holidays").value.split(/\s+/).filter(Boolean);
    api("PUT", "api/business", {
      name: $("biz-name").value, market: $("biz-market").value, address: $("biz-address").value, phone: $("biz-phone").value,
      foodLicence: $("biz-licence").value, taxId: $("biz-taxid").value, taxLabel: $("biz-tax-label").value, taxPercent: $("biz-tax").value,
      upiId: $("biz-upi").value, eWallet: $("biz-wallet").value, invoicePrefix: $("biz-prefix").value, nextInvoice: +$("biz-next").value || 1,
      cutoffDaysBefore: +$("biz-cut-days").value || 0, cutoffHour: +$("biz-cut-hour").value || 0, cutoffMinute: +$("biz-cut-min").value || 0,
      holidays: holidays
    }).then(function (d) { settingsFilled = false; apply(d); flash("Settings saved."); }).catch(fail);
  });

  // ---------- start ----------
  reload().then(function () { clearSub(); loadRoster(); }).catch(fail);
})();
