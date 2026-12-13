package vault

import (
	"encoding/json"
	"strings"
)

const inspectionStampAttr = "data-hermes-vault-slot"

// BuildInspectionJS stamps each visible input so later writes address the same
// controls even if the page reflows between inspection and fill.
func BuildInspectionJS(nonce string) string {
	return strings.ReplaceAll(loginControlInspectionJS, "__NONCE__", jsonQuote(nonce))
}

func guardedScript(template, origin string) string {
	guard := strings.ReplaceAll(originGuardJS, "__EXPECTED_ORIGIN__", jsonQuote(origin))
	return strings.ReplaceAll(template, "__ORIGIN_GUARD__", guard)
}

func fillsJSON(fills []VaultFill) string {
	data, _ := json.Marshal(fills)
	return string(data)
}

// BuildFillJS writes only to stamped controls on the expected origin and
// returns counts. It never returns the values.
func BuildFillJS(fills []VaultFill, origin, nonce string) string {
	script := strings.NewReplacer(
		"__OPTION_MATCH__", optionMatchJS,
		"__FILLS__", fillsJSON(fills),
		"__NONCE__", jsonQuote(nonce),
	).Replace(fillJS)
	return guardedScript(script, origin)
}

// BuildFillVerifyJS reads back the values inside the page. Only counts leave it.
func BuildFillVerifyJS(fills []VaultFill, origin, nonce string, unstamp bool) string {
	script := strings.NewReplacer(
		"__OPTION_MATCH__", optionMatchJS,
		"__FILLS__", fillsJSON(fills),
		"__NONCE__", jsonQuote(nonce),
		"__UNSTAMP__", boolJS(unstamp),
	).Replace(verifyJS)
	return guardedScript(script, origin)
}

// BuildFocusJS focuses one stamped field immediately before trusted input.
func BuildFocusJS(fills []VaultFill, origin, nonce string, refocus bool) string {
	script := strings.NewReplacer(
		"__FILLS__", fillsJSON(fills),
		"__NONCE__", jsonQuote(nonce),
		"__REFOCUS__", boolJS(refocus),
	).Replace(focusJS)
	return guardedScript(script, origin)
}

func BuildOriginCheckJS(origin string) string {
	return `(() => { if (window.location.origin !== ` + jsonQuote(origin) + `) return { __proto__: null, refused: 'origin_changed', found: window.location.origin }; return { __proto__: null, ok: true }; })()`
}

// BuildFrameProbeJS reports whether a frame can take focus between the focus
// check and trusted input. Hidden frames count as well.
func BuildFrameProbeJS() string {
	return `((s) => { const walk = (root) => Array.from(root.querySelectorAll(s)).length > 0 || Array.from(root.querySelectorAll('*')).some((element) => element.shadowRoot && walk(element.shadowRoot)); return walk(document); })("iframe, frame, object, embed")`
}

func BuildClearJS(fills []VaultFill, origin, nonce string) string {
	script := strings.NewReplacer("__FILLS__", fillsJSON(fills), "__NONCE__", jsonQuote(nonce)).Replace(clearJS)
	return guardedScript(script, origin)
}

// BuildUnstampJS removes only this operation's stamps.
func BuildUnstampJS(nonce string) string {
	slot := jsonQuote(inspectionStampAttr + "-" + nonce)
	return `(() => { const slot = ` + slot + `; const roots = [];
  (function walk(root) { roots.push(root);
    for (const e of root.querySelectorAll('*')) if (e.shadowRoot) walk(e.shadowRoot);
  })(document); const find = (s) => roots.flatMap((r) => Array.from(r.querySelectorAll(s)));
  find('[' + slot + ']').forEach((n) => n.removeAttribute(slot));
  return { __proto__: null, unstamped: true }; })()`
}

func boolJS(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

const originGuardJS = `  "use strict";
  if (window.location.origin !== __EXPECTED_ORIGIN__) {
    return { __proto__: null, refused: "origin_changed", found: window.location.origin };
  }`

const optionMatchJS = `  const norm = (t) => String(t || "").trim().toLowerCase();
  const optionMatches = (o, value) => {
    const want = norm(value);
    return [o.value, o.textContent].some((t) => norm(t) === want || norm(t) === want.replace(/^0/, ""));
  };`

const loginControlInspectionJS = `(() => {
  const nonce = __NONCE__;
  const elements = [];
  const forms = [];
  (function walk(root) {
    for (const e of root.querySelectorAll("*")) {
      if (e.tagName === "INPUT" || e.tagName === "SELECT") elements.push(e);
      else if (e.tagName === "FORM") forms.push(e);
      if (e.shadowRoot) walk(e.shadowRoot);
    }
  })(document);
  elements.forEach((element, index) => element.setAttribute("data-hermes-vault-slot-" + nonce, String(index)));
  const out = elements.flatMap((element, index) => {
    if (element.disabled || element.readOnly) return [];
    if (["hidden", "submit", "button", "reset", "file", "image", "checkbox", "radio"].includes(element.type)) return [];
    const style = getComputedStyle(element);
    if (style.display === "none" || style.visibility === "hidden" || element.getClientRects().length === 0) return [];
    const labels = element.labels ? Array.from(element.labels, (l) => l.textContent || "") : [];
    const ariaText = (element.getAttribute("aria-labelledby") || "")
      .split(/\s+/).filter(Boolean)
      .map((id) => { const r = element.getRootNode(); const n = (r.getElementById ? r.getElementById(id) : null) || document.getElementById(id); return n ? (n.textContent || "") : ""; })
      .join(" ");
    const resolvedFormIndex = element.form ? forms.indexOf(element.form) : -1;
    return [{
      autocomplete: element.getAttribute("autocomplete") || "",
      formIndex: resolvedFormIndex >= 0 ? resolvedFormIndex : null,
      index,
      maxLength: element.maxLength > 0 ? element.maxLength : null,
      label: [
        ...labels,
        element.getAttribute("aria-label") || "",
        ariaText,
        element.getAttribute("placeholder") || "",
        element.getAttribute("title") || "",
      ].join(" "),
      name: [element.name, element.id].join(" "),
      type: element.tagName === "SELECT" ? "select" : (element.type || ""),
    }];
  });
  return JSON.stringify(out);
})()`

const fillJS = `(() => {
__ORIGIN_GUARD__
  const fills = __FILLS__;
  const nonce = __NONCE__;
  const slot = "data-hermes-vault-slot-" + nonce;
  const roots = [];
  (function walk(root) {
    roots.push(root);
    for (const e of root.querySelectorAll("*")) if (e.shadowRoot) walk(e.shadowRoot);
  })(document);
  const find = (selector) => roots.flatMap((r) => Array.from(r.querySelectorAll(selector)));
  let filled = 0;
__OPTION_MATCH__
  for (const f of fills) {
    const el = find("[" + slot + '="' + f.index + '"]')[0];
    if (!el || (f.token === "current-password" && el.type !== "password")) continue;
    try {
      if (el.tagName === "SELECT") {
        const opt = Array.from(el.options).find((o) => optionMatches(o, f.value));
        if (opt) { el.value = opt.value; el.dispatchEvent(new Event("change", { bubbles: true, composed: true })); filled += 1; }
        continue;
      }
      el.focus();
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value");
      if (setter && setter.set) { setter.set.call(el, f.value); } else { el.value = f.value; }
      el.dispatchEvent(new InputEvent("input", { bubbles: true, composed: true, data: f.value, inputType: "insertText" }));
      el.dispatchEvent(new Event("change", { bubbles: true, composed: true }));
      if (el.value.length > 0) filled += 1;
    } catch (e) { /* skip */ }
  }
  return { __proto__: null, filled };
})()`

const focusJS = `(() => {
__ORIGIN_GUARD__
  const fills = __FILLS__;
  const nonce = __NONCE__;
  const slot = "data-hermes-vault-slot-" + nonce;
  const f = fills[0];
  if (!f) return { __proto__: null, refused: "not_found" };
  const roots = [];
  (function walk(root) {
    roots.push(root);
    for (const e of root.querySelectorAll("*")) if (e.shadowRoot) walk(e.shadowRoot);
  })(document);
  const find = (selector) => roots.flatMap((r) => Array.from(r.querySelectorAll(selector)));
  const el = find("[" + slot + '="' + f.index + '"]')[0];
  if (!el) return { __proto__: null, refused: "not_found" };
  if (__REFOCUS__) { try { el.focus(); el.select(); } catch (e) { /* detached */ } }
  let active = document.activeElement;
  while (active && active.shadowRoot && active.shadowRoot.activeElement) active = active.shadowRoot.activeElement;
  if (active !== el) return { __proto__: null, refused: "focus_lost", tag: el.tagName, found: active ? active.tagName : null };
  const frameTags = ["IFRAME", "FRAME", "OBJECT", "EMBED"];
  if (find("*").some((e) => frameTags.includes(e.tagName))) return { __proto__: null, refused: "frame_on_page" };
  return { __proto__: null, focused: f.index };
})()`

const clearJS = `(() => {
__ORIGIN_GUARD__
  const fills = __FILLS__;
  const nonce = __NONCE__;
  const slot = "data-hermes-vault-slot-" + nonce;
  const roots = [];
  (function walk(root) {
    roots.push(root);
    for (const e of root.querySelectorAll("*")) if (e.shadowRoot) walk(e.shadowRoot);
  })(document);
  const find = (selector) => roots.flatMap((r) => Array.from(r.querySelectorAll(selector)));
  let cleared = 0;
  for (const f of fills) {
    const el = find("[" + slot + '="' + f.index + '"]')[0];
    if (!el) continue;
    if (el.tagName === "SELECT") continue;
    const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, "value");
    if (setter && setter.set) setter.set.call(el, ""); else el.value = "";
    el.dispatchEvent(new InputEvent("input", { bubbles: true, composed: true, data: "", inputType: "deleteContentBackward" }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
    cleared += 1;
  }
  return { __proto__: null, cleared };
})()`

const verifyJS = `(() => {
__ORIGIN_GUARD__
  const fills = __FILLS__;
  const nonce = __NONCE__;
  const slot = "data-hermes-vault-slot-" + nonce;
  const roots = [];
  (function walk(root) {
    roots.push(root);
    for (const e of root.querySelectorAll("*")) if (e.shadowRoot) walk(e.shadowRoot);
  })(document);
  const find = (selector) => roots.flatMap((r) => Array.from(r.querySelectorAll(selector)));
__OPTION_MATCH__
  const digitsAndSeparators = (v) => /^[\d\s()+\-./]*$/.test(v) && /\d/.test(v);
  const digits = (v) => v.replace(/\D/g, "");
  const groups = (v) => v.match(/\d+/g) || [];
  const sameDigits = (want, shown) => digits(want) === digits(shown);
  const international = (v) => /^\s*\(?\s*\+/.test(v);
  const plusOnlyLeads = (v) => (v.match(/\+/g) || []).length === (international(v) ? 1 : 0);
  const sameMeaning = {
    "cc-number": sameDigits,
    "postal-code": sameDigits,
    "tel": (want, shown) => plusOnlyLeads(want) && plusOnlyLeads(shown)
      && international(want) === international(shown) && sameDigits(want, shown),
    "cc-exp": (want, shown) => {
      const w = groups(want), g = groups(shown);
      if (g.length === 1) return g[0] === digits(want);
      return g.length === w.length && w.every((part, i) => Number(part) === Number(g[i]));
    },
  };
  const holds = (f, shown) => {
    const want = String(f.value);
    if (shown === want) return true;
    const same = sameMeaning[f.token];
    return Boolean(same) && digitsAndSeparators(want) && digitsAndSeparators(shown) && same(want, shown);
  };
  let landed = 0;
  let reverted = 0;
  const missing = [];
  for (const f of fills) {
    const el = find("[" + slot + '="' + f.index + '"]')[0];
    if (!el) { missing.push(f.index); continue; }
    if (el.tagName === "SELECT") {
      const selected = el.options[el.selectedIndex];
      if (selected && optionMatches(selected, f.value)) landed += 1; else reverted += 1;
      continue;
    }
    if (holds(f, String(el.value))) landed += 1; else reverted += 1;
  }
  if (__UNSTAMP__) find("[" + slot + "]").forEach((n) => n.removeAttribute(slot));
  return { __proto__: null, landed, reverted, missing };
})()`
