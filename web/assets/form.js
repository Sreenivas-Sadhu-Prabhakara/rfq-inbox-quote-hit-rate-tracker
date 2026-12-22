/* The customer's form. It says "with the shop" only after the server has
   answered with a reference, which it does only once everything is on disk. */
(function () {
  "use strict";
  var byId = function (id) { return document.getElementById(id); };
  var form = byId("rfq"), flash = byId("flash"), send = byId("send"), key = "", limits = null;

  // The key lets a retry after a lost reply return the first reference. Any
  // change to the form makes a new key, so an edited enquiry is never dropped
  // as a repeat. getRandomValues also works on a plain http address.
  function newKey() {
    key = Array.prototype.map.call(crypto.getRandomValues(new Uint8Array(16)), function (b) { return ("0" + b.toString(16)).slice(-2); }).join("");
  }
  function say(text) {
    flash.textContent = text;
    flash.setAttribute("data-level", "bad");
    flash.hidden = !text;
    if (text) flash.scrollIntoView({ block: "center" });
  }

  newKey();
  form.addEventListener("input", newKey);
  form.addEventListener("change", newKey);

  fetch("api/form").then(function (r) { if (!r.ok) throw new Error(); return r.json(); }).then(function (info) {
    limits = info;
    if (info.shopName) { byId("shop").textContent = info.shopName; document.title = "Request a quote · " + info.shopName; }
    byId("limits").textContent = "PDF, photo or CAD file, up to " + info.maxFiles + " files and " + Math.floor(info.maxBytes / 1048576) + " MB together";
    byId("drawing").accept = info.types.join(",");
    byId("materialBy").add(new Option("Choose", ""));
    info.suppliers.forEach(function (s) { byId("materialBy").add(new Option(s, s)); });
  }).catch(function () {
    send.disabled = true;
    say("The shop's computer is not answering, so this form cannot be sent now. Reload the page to try again, or contact the shop directly.");
  });

  form.addEventListener("submit", function (event) {
    event.preventDefault();
    say("");
    var files = Array.prototype.slice.call(byId("drawing").files);
    var size = files.reduce(function (n, f) { return n + f.size; }, 0);
    if (files.length > limits.maxFiles || size > limits.maxBytes) {
      say("Not sent: attach at most " + limits.maxFiles + " files, " + Math.floor(limits.maxBytes / 1048576) + " MB together.");
      return;
    }
    var data = new FormData(form);
    data.set("key", key);
    send.disabled = true;
    send.textContent = "Sending, keep this page open";
    fetch("api/rfq", { method: "POST", body: data }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (body) {
        if (r.status !== 201 || !body.ref) throw new Error(body.error || "the shop's computer gave no proper answer");
        return body;
      });
    }).then(function (body) {
      byId("ref").textContent = body.ref;
      byId("done-text").textContent = (byId("part").value.trim() || "Your part") + ", " + byId("quantity").value.trim() + " pieces, " +
        (body.files === 0 ? "with no drawing attached." : body.files === 1 ? "with 1 file." : "with " + body.files + " files.");
      form.hidden = true;
      byId("done").hidden = false;
      byId("done").focus();
    }).catch(function (err) {
      var lost = err instanceof TypeError; // fetch itself failed: no answer at all
      say(lost ? "Not confirmed: the connection was lost. Press Send again. If the first try did arrive, you will get the same number back."
        : "Not sent: " + err.message + ".");
    }).finally(function () { send.disabled = false; send.textContent = "Send enquiry"; });
  });

  byId("again").addEventListener("click", function () {
    ["part", "quantity", "drawing", "material", "materialBy", "needBy", "notes"].forEach(function (id) { byId(id).value = ""; });
    newKey();
    byId("done").hidden = true;
    form.hidden = false;
    byId("part").focus();
  });
})();
