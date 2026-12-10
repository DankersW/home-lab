// Glue around htmx: the polling guard, dialogs and menus, the preset picker,
// "hide packed", remembered section open state, focus restore after swaps, and
// toasts.
(function () {
  "use strict";

  const HIDE_PACKED_KEY = "packing:hide-packed";
  const SECTION_STATE_KEY = "packing:sections";
  const TOAST_MS = 6000;

  // ---- Polling guard ------------------------------------------------------
  // The trip body polls every 5s; skip a tick whenever a swap would disrupt
  // the user: typing, a half-written item, an open sheet or menu.
  window.canPoll = function () {
    if (document.hidden) return false;
    if (document.querySelector("dialog[open], details.menu[open]")) return false;
    const active = document.activeElement;
    if (active && active.matches("input:not([type=checkbox]), textarea, select")) return false;
    return !Array.from(document.querySelectorAll("#trip-body input[name=name]")).some((input) => input.value);
  };

  // ---- Dialogs & menus ----------------------------------------------------
  document.addEventListener("click", (event) => {
    const target = event.target;
    document.querySelectorAll("details.menu[open]").forEach((menu) => {
      if (!menu.contains(target) || target.closest(".menu-panel a, .menu-panel button")) menu.open = false;
    });

    const opener = target.closest("[data-open]");
    if (opener) {
      document.getElementById(opener.dataset.open)?.showModal();
      return;
    }
    if (target.closest("[data-close]") || target.matches("dialog")) {
      // A click on the dialog element itself is a click on its backdrop.
      target.closest("dialog")?.close();
    }
  });

  // ---- Preset picker ------------------------------------------------------
  // Sub-presets only show under a checked parent. Clear them when the parent is
  // unchecked, or hidden picks would still be submitted.
  document.addEventListener("change", (event) => {
    const input = event.target;
    if (input.checked || !input.matches(".pick input")) return;
    const subPicks = input.closest(".pick").nextElementSibling;
    if (!subPicks?.matches(".sub-picks")) return;
    subPicks.querySelectorAll("input:checked").forEach((subInput) => {
      subInput.checked = false;
    });
  });

  // ---- Hide packed --------------------------------------------------------
  function applyHidePacked(isHidden) {
    document.body.classList.toggle("hide-packed", isHidden);
    document.querySelectorAll("[data-hide-packed]").forEach((button) => {
      const label = isHidden ? "Show packed items" : "Hide packed items";
      button.setAttribute("aria-pressed", String(isHidden));
      button.setAttribute("aria-label", label);
      button.title = label;
    });
  }

  document.addEventListener("click", (event) => {
    if (!event.target.closest("[data-hide-packed]")) return;
    const isHidden = !document.body.classList.contains("hide-packed");
    localStorage.setItem(HIDE_PACKED_KEY, isHidden ? "1" : "0");
    applyHidePacked(isHidden);
  });

  // ---- Section open state -------------------------------------------------
  // Polling re-renders sections, so remember sections the user opened or
  // closed by hand. The choice only sticks while the section's completeness is
  // unchanged: finishing a section still collapses it.
  function readSectionState() {
    try {
      return JSON.parse(localStorage.getItem(SECTION_STATE_KEY)) || {};
    } catch {
      return {};
    }
  }

  document.addEventListener("click", (event) => {
    const summary = event.target.closest("details.section > summary");
    if (!summary) return;
    const section = summary.parentElement;
    const state = readSectionState();
    // The click fires before the browser toggles, so the new state is the inverse.
    state[section.dataset.section] = { open: !section.open, complete: section.classList.contains("complete") };
    localStorage.setItem(SECTION_STATE_KEY, JSON.stringify(state));
  });

  function applySectionState(root) {
    const state = readSectionState();
    root.querySelectorAll("details.section[data-section]").forEach((section) => {
      const saved = state[section.dataset.section];
      if (saved && saved.complete === section.classList.contains("complete")) section.open = saved.open;
    });
  }

  // ---- Focus restore ------------------------------------------------------
  // Swaps replace the focused element; put focus back on its replacement so
  // adding several items in a row, or ticking with a keyboard, keeps flowing.
  let refocusSelector = null;

  document.addEventListener("htmx:beforeRequest", (event) => {
    if (event.detail.requestConfig?.verb === "get") return;
    const form = event.detail.elt.closest?.("form[data-refocus]");
    if (form) {
      refocusSelector = `form[data-refocus="${form.dataset.refocus}"] input[name=name]`;
    } else if (document.activeElement?.id) {
      refocusSelector = "#" + CSS.escape(document.activeElement.id);
    }
  });

  document.addEventListener("htmx:afterSettle", () => {
    if (!refocusSelector) return;
    document.querySelector(refocusSelector)?.focus({ preventScroll: true });
    refocusSelector = null;
  });

  // ---- Request outcomes ---------------------------------------------------
  document.addEventListener("htmx:afterRequest", (event) => {
    const elt = event.detail.elt;
    if (!event.detail.successful || !elt.matches) return;
    if (elt.matches("[data-close-on-success]")) {
      elt.reset();
      elt.closest("dialog")?.close();
    }
    if (elt.matches("[data-toast]")) clearToast();
  });

  document.addEventListener("htmx:responseError", (event) => {
    refocusSelector = null;
    showToast(event.detail.xhr.responseText.trim() || "Something went wrong.");
  });

  document.addEventListener("htmx:sendError", (event) => {
    refocusSelector = null;
    if (event.detail.requestConfig?.verb === "get") return; // a missed poll is harmless
    showToast("Can't reach the server. Check your connection.");
  });

  // ---- Toasts -------------------------------------------------------------
  let toastTimer = null;

  function scheduleToastHide() {
    clearTimeout(toastTimer);
    toastTimer = setTimeout(clearToast, TOAST_MS);
  }

  function clearToast() {
    clearTimeout(toastTimer);
    document.getElementById("toast")?.replaceChildren();
  }

  function showToast(message) {
    const toast = document.createElement("div");
    toast.className = "toast error";
    toast.setAttribute("role", "alert");
    const text = document.createElement("span");
    text.className = "toast-text";
    text.textContent = message;
    toast.append(text);
    document.getElementById("toast")?.replaceChildren(toast);
    scheduleToastHide();
  }

  // ---- Boot ---------------------------------------------------------------
  function onLoad(root) {
    applySectionState(root);
    if (root.querySelector?.("[data-toast]") || root.matches?.("[data-toast]")) scheduleToastHide();
  }

  // Deferred after htmx, so the DOM is parsed and htmx.onLoad also sees the
  // initial page load.
  applyHidePacked(localStorage.getItem(HIDE_PACKED_KEY) === "1");
  htmx.onLoad(onLoad);
})();
