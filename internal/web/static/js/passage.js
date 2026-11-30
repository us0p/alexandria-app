// Scrolls the Note reader to the passage a Reread points at. The reader
// loads this script only when it has a passage; it runs on a full page load
// and when htmx swaps the reader in.
(function () {
  var p = document.getElementById("passage");
  // Inside a Note tab, tabs.js scrolls the panel itself.
  if (p && !p.closest(".c-tabpanel--note") && p.scrollIntoView) p.scrollIntoView({ block: "center" });
})();
