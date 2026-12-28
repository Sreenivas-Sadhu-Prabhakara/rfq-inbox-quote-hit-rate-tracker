/* The shop's screens. Every rule and every sum lives behind /api: this file
 * draws the answers and works nothing out. Text goes in through textContent
 * only, because much of it was typed by strangers. */
(function () {
  "use strict";

  /* ---------- helpers ---------- */

  function byId(id) { return document.getElementById(id); }

  // h("p", {className: "x"}, "text", node, ...) builds an element.
  function h(tag, props) {
    var node = document.createElement(tag);
    Object.keys(props || {}).forEach(function (k) {
      if (k === "on") Object.keys(props.on).forEach(function (e) { node.addEventListener(e, props.on[e]); });
      else if (k in node) node[k] = props[k];
      else node.setAttribute(k, props[k]);
    });
    Array.prototype.slice.call(arguments, 2).flat().forEach(function (c) {
      if (c !== null && c !== undefined && c !== "") node.append(c);
    });
    return node;
  }

  var ids = 0;
  function field(label, input, hint) {
    input.id = input.id || "f" + (++ids);
    return h("div", { className: "field" }, h("label", { htmlFor: input.id }, label, hint ? h("span", { className: "hint" }, " " + hint) : null), input);
  }
  function text(value, props) { return h("input", Object.assign({ type: "text", value: value || "" }, props || {})); }
  function figure(value) { return text(value, { inputmode: "decimal", autocomplete: "off" }); }
  function dateInput(value) { return h("input", { type: "date", value: value || "" }); }
  // A date that starts as "today + offset" keeps up with the clock until the
  // user types one, so a page left open overnight does not offer yesterday.
  function todayInput(offset, input) {
    input = input || dateInput("");
    input.value = addDays(state.today, offset);
    input.dataset.today = String(offset);
    input.addEventListener("input", function () { delete input.dataset.today; });
    return input;
  }
  function pick(values, first) {
    var s = h("select");
    if (first) s.add(new Option(first, ""));
    values.forEach(function (v) { Array.isArray(v) ? s.add(new Option(v[1], v[0])) : s.add(new Option(v, v)); });
    return s;
  }
  function button(label, kind, click) { return h("button", { type: "button", className: "btn " + kind, on: { click: click } }, label); }

  function flash(message, bad) {
    var box = byId("flash");
    box.textContent = message;
    if (bad) box.setAttribute("data-level", "bad"); else box.removeAttribute("data-level");
    box.hidden = !message;
    if (message) box.scrollIntoView({ block: "nearest" });
  }
  function fail(err) { flash(err.message, true); }

  function api(method, path, body) {
    var options = { method: method };
    if (body instanceof FormData) options.body = body;
    else if (body !== undefined) { options.headers = { "Content-Type": "application/json" }; options.body = JSON.stringify(body); }
    return fetch("api/" + path, options).catch(function () {
      throw new Error("The tool is not answering, so nothing was saved. Is it still running?");
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (data) {
        if (!r.ok) throw new Error(data.error || "The tool answered with error " + r.status + ". Nothing was saved.");
        return data;
      });
    });
  }

  function day(iso) { // "2026-12-05" to "5 Dec 2026"
    if (!iso) return "";
    var p = iso.split("-");
    return Number(p[2]) + " " + "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split(" ")[p[1] - 1] + " " + p[0];
  }
  function moment(stamp) { return new Date(stamp).toLocaleString([], { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" }); }
  function days(n) { return n === 0 ? "today" : n === 1 ? "1 day" : n + " days"; }
  function addDays(iso, n) { var d = new Date(iso + "T00:00:00Z"); d.setUTCDate(d.getUTCDate() + n); return d.toISOString().slice(0, 10); }

  /* ---------- state and tabs ---------- */

  var state = null, openId = 0, filter = "todo", costing = null, tab = "inbox", stale = false;
  var tabs = Array.prototype.slice.call(document.querySelectorAll("[data-tab]"));

  function show(name) {
    tab = name;
    tabs.forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-tab") === name));
      byId("panel-" + b.getAttribute("data-tab")).hidden = b.getAttribute("data-tab") !== name;
    });
    if (!state) return;
    if (name === "inbox") drawInbox();
    if (name === "rate") drawRate();
    if (name === "link") drawLink();
  }
  tabs.forEach(function (b) {
    b.addEventListener("click", function () {
      flash("");
      if (b.getAttribute("data-tab") === "inbox") openId = 0;
      show(b.getAttribute("data-tab"));
    });
  });

  // act sends a change and redraws from the state that comes back.
  function act(method, path, body, done) {
    return api(method, path, body).then(function (next) {
      state = next;
      show(tab);
      flash(done);
      return true;
    }).catch(function (err) { fail(err); return false; });
  }

  // New enquiries arrive while the page is open.
  function refresh() {
    api("GET", "state").then(function (next) {
      var rolled = next.today !== state.today;
      state = next;
      if (rolled) document.querySelectorAll("input[data-today]").forEach(function (i) { i.value = addDays(state.today, Number(i.dataset.today)); });
      if (stale) { stale = false; flash(""); }
      if ((tab === "inbox" && !openId) || tab === "link") show(tab);
    }).catch(function () {
      stale = true;
      flash("The tool is not answering. What you see here may be out of date, and new enquiries are not coming in. Start it again.", true);
    });
  }

  /* ---------- inbox ---------- */

  var names = { toquote: "To quote", tosend: "Quote not sent", waiting: "Waiting", won: "Won", lost: "Lost", noanswer: "No answer", leftout: "Left out" };
  var chipKind = { toquote: "do", tosend: "do", won: "won", lost: "lost" };
  var filters = {
    todo: ["To do", function (e) { return e.status === "toquote" || e.status === "tosend" || e.pastValid; }],
    waiting: ["Waiting for answer", function (e) { return e.status === "waiting"; }],
    decided: ["Decided", function (e) { return ["won", "lost", "noanswer"].indexOf(e.status) >= 0; }],
    leftout: ["Left out", function (e) { return e.status === "leftout"; }],
    all: ["All", function () { return true; }]
  };

  function chip(e) { return h("span", { className: "chip " + (e.pastValid ? "do" : chipKind[e.status] || "") }, e.pastValid ? "Waiting, price ran out" : names[e.status]); }

  function drawInbox() {
    var panel = byId("panel-inbox"), current = state.enquiries.find(function (e) { return e.id === openId; });
    if (current) { drawEnquiry(panel, current); return; }
    costing = null;
    var list = state.enquiries.filter(filters[filter][1]);
    // Work to do is listed oldest first, the rest newest first.
    if (filter === "todo" || filter === "waiting") list.sort(function (a, b) { return b.waitDays - a.waitDays; }); else list.reverse();
    var missing = state.enquiries.filter(function (e) { return e.files.some(function (f) { return f.missing; }); });
    panel.replaceChildren(
      h("h2", {}, "Enquiries"),
      doorWarning() || "",
      missing.length ? h("div", { className: "warnbox" }, "Drawings are missing from the folder for " + missing.map(function (e) { return e.ref; }).join(", ") + ". Put them back from your backup, or ask the customer again.") : "",
      h("div", { className: "filters seg", role: "group", "aria-label": "Show" }, Object.keys(filters).map(function (k) {
        return h("button", { type: "button", "aria-pressed": String(k === filter), on: { click: function () { filter = k; drawInbox(); } } },
          filters[k][0] + " (" + state.enquiries.filter(filters[k][1]).length + ")");
      })),
      list.length ? h("div", {}, list.map(function (e) {
        var last = e.quotes[e.quotes.length - 1];
        return h("button", { type: "button", className: "rowbtn", on: { click: function () { open(e.id); } } },
          h("span", { className: "top" }, h("span", {}, e.ref), h("span", { className: "who2" }, e.customer), chip(e)),
          h("span", { className: "sub2" }, e.part + ", " + e.quantity + " pieces" + (last ? ", quoted " + last.total : "")),
          h("span", { className: "sub2" }, (e.status === "waiting" ? "Quote sent " + (e.waitDays ? days(e.waitDays) + " ago" : "today")
            : "Received " + day(e.receivedOn) + (e.status === "toquote" || e.status === "tosend" ? (e.waitDays ? ", waiting " + days(e.waitDays) : ", today") : "")) + " · " + e.channel));
      })) : h("p", {}, state.enquiries.length ? "None in this list." : "No enquiries yet. Add one yourself, or give customers the link.")
    );
  }

  function doorWarning() {
    if (state.door.open) return null;
    return h("div", { className: "warnbox" }, "The customer link is shut, so nothing can arrive here by itself. See Customer link.");
  }

  function open(id) { openId = id; costing = null; flash(""); show("inbox"); window.scrollTo(0, 0); }

  /* ---------- one enquiry ---------- */

  function fact(label, value) { return value ? h("div", {}, h("dt", {}, label), h("dd", {}, value)) : null; }

  function drawEnquiry(panel, e) {
    var isOpen = ["toquote", "tosend", "waiting"].indexOf(e.status) >= 0;
    var newest = e.quotes[e.quotes.length - 1];
    var path = "enquiries/" + e.id + "/";
    if (isOpen && !costing) costing = costForm(e);
    panel.replaceChildren(...[
      button("Back to the list", "ghost small", function () { openId = 0; flash(""); drawInbox(); }),
      h("h2", { className: "block" }, e.ref + ": " + e.part + " ", chip(e)),
      h("dl", { className: "facts" },
        fact("Quantity asked", e.quantity + " pieces"),
        fact("From", [e.contact.name, e.contact.company].filter(Boolean).join(", ")),
        fact("Phone", e.contact.phone), fact("Email", e.contact.email),
        fact("Material", e.material || "Not stated"),
        fact("Material supply, in the customer's words", e.materialBy),
        fact("Needed by", day(e.needBy)),
        fact("Received", day(e.receivedOn) + " by " + e.channel.replace("Link", "customer link")),
        fact("Entered here", moment(e.recordedAt)),
        fact("Notes", e.notes)),
      h("div", {}, h("strong", {}, "Drawings: "), e.files.length ? e.files.map(function (f, i) {
        return h("p", {}, f.missing ? h("strong", {}, f.name + " is MISSING or damaged in the drawings folder")
          : h("a", { href: "api/enquiries/" + e.id + "/files/" + i, download: f.name }, f.name), " (" + Math.max(1, Math.round(f.size / 1024)) + " KB)");
      }) : "none attached"),
      e.files.length && e.channel === "Link" ? h("p", { className: "hintp" }, "These files came from outside. Open them with the same care as an email attachment.") : null,
      customerPicker(e, path),
      newest && !newest.sentOn && isOpen ? h("div", { className: "block" }, sendBox(e, newest, path)) : null,
      e.status === "waiting" ? h("div", { className: "block" }, resultBox(e, path)) : null,
      isOpen ? h("div", { className: "block" }, h("h3", {}, newest ? "New price for this enquiry" : "Work out a quote"), costing) : null,
      e.quotes.length ? h("div", { className: "block" }, h("h3", {}, "Quotes"), e.quotes.slice().reverse().map(function (q) { return quoteDetails(e, q); })) : null,
      isOpen ? leaveOut(path) : h("div", { className: "block" }, button("Reopen this enquiry", "ghost", function () {
        act("POST", path + "outcome", { result: "reopened" }, "Reopened.");
      })),
      (e.outcomes || []).length ? h("div", { className: "block" }, h("h3", {}, "History"), h("ul", {}, e.outcomes.map(function (o) {
        return h("li", {}, (o.result === "reopened" ? "Reopened" : names[o.result] + (o.quote ? ", quote " + o.quote : "")) + " on " + day(o.on) +
          (o.reason ? ": " + o.reason : "") + (o.note ? ". " + o.note : "") + " (entered " + moment(o.recordedAt) + ")");
      }))) : null
    ].filter(Boolean));
  }

  function customerPicker(e, path) {
    var who = pick(state.customers.map(function (c) { return [String(c.id), c.name]; }).concat([["0", "A new customer"]]));
    var fresh = text("", { maxLength: 120 }), freshField = field("New customer's name", fresh);
    who.value = String(e.customerId);
    freshField.hidden = true;
    who.addEventListener("change", function () { freshField.hidden = who.value !== "0"; });
    return h("details", {}, h("summary", {}, "Counted under customer: " + e.customer),
      h("p", { className: "hintp" }, "The hit rate groups enquiries by this. Details as typed stay as they are."),
      h("div", { className: "row2" }, field("Customer", who), freshField),
      button("Change customer", "ghost small", function () { act("POST", path + "customer", { customer: Number(who.value), newName: fresh.value }, "Customer changed."); }));
  }

  function sendBox(e, q, path) {
    var on = todayInput(0), message = h("textarea", { readOnly: true, rows: 9, value: q.message.text });
    return h("div", {},
      h("h3", {}, "Quote " + q.no + " is saved but not sent"),
      h("p", { className: "hintp" }, "This tool sends nothing. Send the message yourself, then mark it here. Until then it is not in the hit rate."),
      field("Message to the customer", message),
      h("div", { className: "btnrow" },
        h("a", { className: "btn ghost", href: q.message.whatsapp, target: "_blank", rel: "noopener noreferrer" }, q.message.dials ? "Open WhatsApp to +" + q.message.dials : "Open WhatsApp and choose the contact"),
        q.message.email ? h("a", { className: "btn ghost", href: q.message.email }, "Open an email to " + e.contact.email) : null,
        button("Copy the message", "ghost", function () {
          navigator.clipboard.writeText(q.message.text).then(function () { flash("Copied."); }, function () { message.select(); flash("Could not copy by itself. The message is selected: copy it now.", true); });
        })),
      h("div", { className: "row2 block" }, field("Date you sent it", on)),
      button("I have sent this quote", "primary", function () { act("POST", path + "sent", { quote: q.no, on: on.value }, "Quote " + q.no + " marked as sent."); }));
  }

  function resultBox(e, path) {
    var sent = e.quotes.filter(function (q) { return q.sentOn; }).reverse();
    var which = pick(sent.map(function (q) { return [String(q.no), "Quote " + q.no + ", " + q.total]; }));
    var what = pick([["won", "Won, they ordered"], ["lost", "Lost"], ["noanswer", "No answer, closing it"]], "Choose");
    var why = pick(state.lostReasons, "Choose"), whyField = field("Why was it lost?", why);
    var on = todayInput(0), note = text("", { maxLength: 500 });
    whyField.hidden = true;
    what.addEventListener("change", function () { whyField.hidden = what.value !== "lost"; });
    return h("div", {}, h("h3", {}, "What did the customer say?"),
      h("div", { className: "row2" }, field("Result", what), whyField, field("Which quote", which), field("Date", on), field("Note", note, "optional")),
      button("Save result", "primary", function () {
        act("POST", path + "outcome", { result: what.value, quote: Number(which.value), on: on.value, reason: what.value === "lost" ? why.value : "", note: note.value }, "Result saved.");
      }));
  }

  function leaveOut(path) {
    var why = pick(state.leftOutReasons, "Choose"), note = text("", { maxLength: 500 });
    return h("details", { className: "block" }, h("summary", {}, "Not quoting this, or it should not count"),
      h("div", { className: "row2" }, field("Reason", why), field("Note", note, "optional")),
      button("Leave it out", "ghost", function () { act("POST", path + "outcome", { result: "leftout", reason: why.value, note: note.value }, "Left out of the hit rate."); }));
  }

  function costTable(lines, total) {
    return h("table", { className: "breakdown" }, h("tbody", {}, lines.map(function (l) {
      return h("tr", {}, h("td", {}, l.label), h("td", { className: "num" }, l.amount));
    }), h("tr", { className: "total" }, h("td", {}, "Cost of the lot"), h("td", { className: "num" }, total))));
  }

  function quoteDetails(e, q) {
    return h("details", {}, h("summary", {}, "Quote " + q.no + ": " + q.unit + " each, " + q.total + " for " + q.quantity + " pieces, " + (q.sentOn ? "sent " + day(q.sentOn) : "not sent")),
      costTable(q.lines, q.costTotal),
      h("p", { className: "hintp" }, q.profit + ". Valid until " + day(q.validUntil) + "." + (q.delivery ? " Delivery: " + q.delivery + "." : "") + " Saved " + moment(q.savedAt) + "."));
  }

  /* ---------- the costing form ---------- */

  function costForm(e) {
    var last = e.quotes.length ? e.quotes[e.quotes.length - 1].form : null, usual = state.settings;
    var start = last || { quantity: String(e.quantity), material: "", outside: "", operations: [{ machine: "", rate: "", setup: "", cycle: "" }],
      reject: usual.reject, overhead: usual.overhead, markup: usual.markup, unitPrice: "", delivery: "" };
    var f = {};
    ["quantity", "material", "outside", "reject", "overhead", "markup", "unitPrice"].forEach(function (k) { f[k] = figure(start[k]); });
    f.delivery = text(start.delivery, { maxLength: 200, placeholder: "for example 10 working days from order" });
    f.validUntil = todayInput(Number(usual.validDays));

    var rows = h("div"), ops = [];
    var known = h("datalist", { id: "known-machines" }, usual.machines.map(function (m) { return h("option", { value: m.name }); }));
    function addOp(o) {
      var op = { machine: text(o.machine, { maxLength: 80, autocomplete: "off" }), rate: figure(o.rate), setup: figure(o.setup), cycle: figure(o.cycle) };
      op.machine.setAttribute("list", "known-machines");
      var filled = o.rate || null; // the rate that belongs to the machine named: from the rate list, or carried over from the last quote
      op.machine.addEventListener("input", function () {
        var m = usual.machines.find(function (x) { return x.name.toLowerCase() === op.machine.value.trim().toLowerCase(); });
        if (m) { op.rate.value = filled = m.rate; } else if (filled !== null && op.rate.value === filled) { op.rate.value = ""; filled = null; } // another machine's rate must not stay behind
      });
      var row = h("div", { className: "row4" }, field("Machine", op.machine), field("Rate per hour", op.rate), field("Setup, minutes", op.setup, "whole lot"), field("Run, minutes", op.cycle, "per piece"),
        button("Remove", "ghost small", function () { ops.splice(ops.indexOf(op), 1); row.remove(); price(); }));
      ops.push(op);
      rows.append(row);
    }
    start.operations.forEach(addOp);

    function typed() {
      var out = { operations: ops.map(function (o) { return { machine: o.machine.value, rate: o.rate.value, setup: o.setup.value, cycle: o.cycle.value }; }) };
      Object.keys(f).forEach(function (k) { out[k] = f[k].value; });
      return out;
    }

    var result = h("div", { "aria-live": "polite" }), save = button("Save this quote", "primary", function () {
      save.disabled = true;
      var kept = costing;
      costing = null; // a saved quote starts the next form from itself
      act("POST", "enquiries/" + e.id + "/quotes", typed(), "Quote saved. It still has to be sent.").then(function (ok) {
        if (!ok) { costing = kept; save.disabled = false; }
      });
    });
    var turn = 0, timer = 0;
    // Any change takes the old answer away at once, so a price on screen always
    // belongs to the figures on screen.
    function price() {
      var mine = ++turn;
      save.disabled = true;
      result.replaceChildren();
      clearTimeout(timer);
      timer = setTimeout(function () {
        api("POST", "enquiries/" + e.id + "/price", typed()).then(function (p) {
          if (mine !== turn) return;
          save.disabled = false;
          result.replaceChildren(
            p.warnings.length ? h("div", { className: "warnbox" }, p.warnings.map(function (w) { return h("p", {}, w); })) : "",
            h("div", { className: "answer" }, h("div", { className: "s" }, "Price per piece, before tax"), h("div", { className: "v" }, p.unit),
              h("div", { className: "s" }, p.total + " for " + p.quantity + " pieces"), h("div", { className: "s" }, p.profit),
              p.unit !== p.suggested ? h("div", { className: "s" }, "The costing suggests " + p.suggested + " a piece.") : ""),
            costTable(p.lines, p.costTotal));
        }).catch(function (err) {
          if (mine === turn) result.replaceChildren(h("div", { className: "warnbox" }, "No price yet.\n" + err.message));
        });
      }, 250);
    }
    var node = h("div", {}, known,
      h("p", { className: "hintp" }, "Fill in every box. Type 0 where there is no cost."),
      h("div", { className: "row3" }, field("Quantity, good pieces", f.quantity), field("Material", f.material, "per piece"), field("Outside work", f.outside, "per piece")),
      rows, button("Add an operation", "ghost small", function () { addOp({}); price(); }),
      h("div", { className: "row3 block" }, field("Rejection %", f.reject, "of pieces made"), field("Overhead %", f.overhead, "added on cost"), field("Profit %", f.markup, "added on cost, not a share of the price")),
      result,
      h("div", { className: "row3" }, field("Your price per piece", f.unitPrice, "blank uses the suggested price"), field("Price valid until", f.validUntil), field("Delivery", f.delivery, "optional")),
      save);
    node.addEventListener("input", price);
    price();
    return node;
  }

  /* ---------- hit rate ---------- */

  function rateText(t) { return t.rate || "No results yet"; }

  function rateTable(title, first, rows) {
    var heads = [first, "Hit rate", "Quoted", "Won", "Lost", "Lost on price", "No answer", "Waiting"];
    // data-label lets a phone show each row as label: value pairs instead of cutting columns off
    function cell(i, content) { return h("td", { className: i ? "num" : "", "data-label": heads[i] }, content); }
    return h("div", {}, h("h3", {}, title), h("div", { className: "tablewrap", tabIndex: 0, role: "region", "aria-label": title },
      h("table", { className: "breakdown stack" },
        h("thead", {}, h("tr", {}, heads.map(function (c, i) { return h("th", { className: i ? "num" : "", scope: "col" }, c); }))),
        h("tbody", {}, rows.map(function (t) {
          return h("tr", {}, cell(0, t.label),
            cell(1, [t.few ? t.won + " of " + (t.won + t.lost + t.noAnswer) : t.quoted ? rateText(t) : "No quotes", t.few ? h("span", { className: "few" }, t.rate + ", too few to rely on") : null]),
            [t.quoted, t.won, t.lost, t.lostOnPrice, t.noAnswer, t.waiting].map(function (n, i) { return cell(i + 2, String(n)); }));
        })))));
  }

  function drawRate() {
    var from = byId("r-from").value, to = byId("r-to").value, body = byId("rate-body");
    api("GET", "hitrate?from=" + encodeURIComponent(from) + "&to=" + encodeURIComponent(to)).then(function (r) {
      if (from !== byId("r-from").value || to !== byId("r-to").value) return;
      var a = r.all, decided = a.won + a.lost + a.noAnswer;
      var notes = [];
      if (a.waiting) notes.push(a.waiting + (a.waiting === 1 ? " quote is" : " quotes are") + " still waiting for an answer. Counting those too, the rate will end between " + a.low + " and " + a.high + ".");
      if (a.pastValid) notes.push(a.pastValid + " of those " + (a.pastValid === 1 ? "is" : "are") + " past the valid until date. Ask, then record the answer.");
      if (r.neverQuoted) notes.push(r.neverQuoted + (r.neverQuoted === 1 ? " enquiry has" : " enquiries have") + " no quote marked as sent, so the rate does not include " + (r.neverQuoted === 1 ? "it." : "them."));
      if (r.leftOut) notes.push(r.leftOut + " left out by you" + (r.leftOutSent ? ", " + r.leftOutSent + " of them after a quote had been sent." : "."));
      body.replaceChildren(...[
        h("div", { className: "answer" }, h("div", { className: "s" }, "Orders won out of quotes with a result"), h("div", { className: "v" }, a.few ? a.won + " of " + decided : rateText(a)),
          a.few ? h("div", { className: "s" }, "That is " + a.rate + ", but from too few results to rely on. Wait for 10 or more.")
            : decided ? h("div", { className: "s" }, a.won + " won of " + decided + " with a result.") : null),
        notes.length ? h("div", { className: "warnbox" }, notes.map(function (n) { return h("p", {}, n); })) : null,
        r.lookalikes.length ? h("div", { className: "warnbox" }, h("p", {}, "These may be one customer under two names, which would split their hit rate:"), r.lookalikes.map(function (l) {
          return h("p", {}, l.a.name + " and " + l.b.name + " ", button("Count as one", "ghost small", function () { act("POST", "merge", { from: l.b.id, into: l.a.id }, l.b.name + " is now counted under " + l.a.name + "."); }));
        })) : null,
        r.customers.length ? rateTable("By customer", "Customer", r.customers) : null,
        rateTable("By price band", "Total of the quote", r.bands),
        h("p", { className: "hintp" }, "Each enquiry counts once, however many prices you sent for it. A quote you closed with no answer counts as not won. The band is the total of the quote the customer answered, or the latest one sent.")
      ].filter(Boolean));
    }).catch(function (err) { body.replaceChildren(); fail(err); });
  }
  byId("r-from").addEventListener("change", function () { flash(""); drawRate(); });
  byId("r-to").addEventListener("change", function () { flash(""); drawRate(); });

  /* ---------- customer link ---------- */

  function drawLink() {
    var panel = byId("panel-link"), d = state.door, link = state.settings.publicLink;
    if (panel.contains(document.activeElement) && document.activeElement.tagName === "INPUT") return; // someone is typing here
    var input = text(link, { placeholder: "https://", inputmode: "url" });
    var status = !d.open ? ["Shut: customers cannot reach the form", "Start the tool again with -form-addr 0.0.0.0:8081 to open it."]
      : d.localOnly ? ["Open to this computer only", "It listens on " + d.addr + ". Customers reach it only if a tunnel or web server on this computer passes requests on to it."]
      : ["Listening on " + d.addr, d.urls.length ? "Devices on your own network can use " + d.urls.join(" or ") + ". Customers elsewhere need a public address." : ""];
    panel.replaceChildren(...[
      h("h2", {}, "The link you give customers"),
      h("div", { className: "answer" }, h("div", { className: "v" }, status[0]), h("div", { className: "s" }, status[1])),
      h("dl", { className: "facts" },
        d.open ? fact("Form last opened", d.lastOpened ? moment(d.lastOpened) : "Not once since the tool started, " + moment(d.started)) : null,
        fact("Last enquiry through the form", d.lastReceived ? moment(d.lastReceived) : "None yet")),
      h("form", { on: { submit: function (event) {
        event.preventDefault();
        input.blur();
        act("PUT", "settings", Object.assign({}, state.settings, { publicLink: input.value }), "Link saved.");
      } } }, field("Address customers use", input, "saved here so you can share it"), h("button", { type: "submit", className: "btn ghost small" }, "Save link")),
      link ? h("div", { className: "btnrow" },
        h("a", { className: "btn primary", target: "_blank", rel: "noopener noreferrer", href: "https://wa.me/?text=" + encodeURIComponent("Send us your drawing and quantity here for a price: " + link) }, "Share the link on WhatsApp"),
        button("Copy the link", "ghost", function () { navigator.clipboard.writeText(link).then(function () { flash("Copied."); }, function () { flash("Could not copy. Select the address above and copy it.", true); }); })) : null,
      link.indexOf("http://") === 0 ? h("div", { className: "warnbox" }, "This address starts with http://, so drawings and phone numbers travel unprotected. Use https:// for customers outside your building.") : null,
      h("h3", {}, "Before you give the link out"),
      h("ol", { className: "steps" },
        h("li", {}, "The link works only while this computer is on, online and running the tool."),
        h("li", {}, "For customers outside your building, the form's address needs a public https address. Whoever looks after your website or router can set up a tunnel or reverse proxy to it. Point it at the form's address, never at this screen's."),
        h("li", {}, "This tool cannot see whether the link works from outside. Test it: turn Wi-Fi off on your phone, open the link, send a test enquiry, and check that it shows up in the inbox. Then leave the test out as “Not a real enquiry”.")),
      h("p", {}, h("a", { href: "form.html", target: "_blank" }, "See the form as customers see it"), ". Anything sent from there is saved as a real enquiry.")
    ].filter(Boolean));
  }

  /* ---------- add and settings ---------- */

  var addForm = byId("add-form");
  function resetAdd() {
    addForm.reset();
    todayInput(0, byId("a-received"));
  }
  addForm.addEventListener("submit", function (event) {
    event.preventDefault();
    var submit = addForm.querySelector("[type=submit]");
    submit.disabled = true;
    api("POST", "enquiries", new FormData(addForm)).then(function (saved) {
      resetAdd();
      return api("GET", "state").then(function (next) { state = next; open(saved.id); flash(saved.ref + " added."); });
    }).catch(fail).finally(function () { submit.disabled = false; });
  });

  function machineRow(m) {
    var row = h("div", { className: "rowm" }, field("Machine", text(m.name, { maxLength: 80 })), field("Rate per hour", figure(m.rate)),
      button("Remove", "ghost small", function () { row.remove(); }));
    byId("s-machines").append(row);
  }
  byId("s-add-machine").addEventListener("click", function () { machineRow({}); });

  function fillSettings() {
    var s = state.settings;
    byId("s-shop").value = s.shopName;
    byId("s-currency").value = s.currency;
    byId("s-reject").value = s.reject;
    byId("s-overhead").value = s.overhead;
    byId("s-markup").value = s.markup;
    byId("s-days").value = s.validDays;
    byId("s-machines").replaceChildren();
    (s.machines.length ? s.machines : [{}]).forEach(machineRow);
    byId("s-bands").replaceChildren(...[0, 1, 2, 3, 4].map(function (i) { return field("Limit " + (i + 1), figure(s.bands[i])); }));
    byId("s-path").textContent = state.dataFile + "\n" + state.filesDir;
  }
  byId("settings-form").addEventListener("submit", function (event) {
    event.preventDefault();
    function values(id) { return Array.prototype.map.call(byId(id).querySelectorAll("input"), function (i) { return i.value; }); }
    var m = values("s-machines"), machines = [];
    for (var i = 0; i < m.length; i += 2) machines.push({ name: m[i], rate: m[i + 1] });
    act("PUT", "settings", { shopName: byId("s-shop").value, currency: byId("s-currency").value, publicLink: state.settings.publicLink, machines: machines,
      reject: byId("s-reject").value, overhead: byId("s-overhead").value, markup: byId("s-markup").value, validDays: byId("s-days").value, bands: values("s-bands") }, "Settings saved.")
      .then(function (ok) { if (ok) fillSettings(); });
  });

  /* ---------- start ---------- */

  api("GET", "state").then(function (first) {
    state = first;
    state.channels.forEach(function (c) { byId("a-channel").add(new Option(c, c)); });
    byId("a-by").add(new Option("Choose", ""));
    state.suppliers.forEach(function (c) { byId("a-by").add(new Option(c, c)); });
    resetAdd();
    fillSettings();
    show(tab);
    setInterval(refresh, 30000);
  }).catch(function (err) { byId("panel-inbox").replaceChildren(h("p", {}, "Your enquiries could not be loaded.")); fail(err); });
})();
