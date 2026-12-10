// From Atlas Graph to the starmap (ADR-0592, AKE11 part B).
//
// The two graphs name the same things differently. The knowledge graph names an
// application by its portable key, a process by application and process id, a worker by
// its name; the starmap names a process by its deployment and a worker by its connector.
// So a link carries the knowledge id, and the starmap finds the node from what it holds
// itself: nothing here guesses an id the starmap may not use.

// STARMAP_KINDS are the knowledge kinds the starmap draws. Capabilities, value streams,
// classes and the asserted layer are not on it.
export const STARMAP_KINDS = new Set(["application", "process", "definition", "worker", "decision"]);

// RETURN_KEY keeps, for this tab only, the console's address to come back to.
export const RETURN_KEY = "atlas.graph.return";

// onStarmap says whether the starmap can show a knowledge node.
export const onStarmap = (id) => STARMAP_KINDS.has(String(id).split(":")[0]);

// starmapHash opens the starmap on a knowledge node.
export const starmapHash = (id) => "#/panorama/starmap?node=" + encodeURIComponent(id);

// meshNodeFor finds the starmap node a knowledge id names in graph, the starmap's
// payload. It returns {id} or null; near is set when it found the process of a
// definition whose version the starmap does not draw.
export function meshNodeFor(graph, kid) {
  const cut = String(kid).indexOf(":");
  if (cut < 0) return null;
  const kind = kid.slice(0, cut), rest = kid.slice(cut + 1);
  const nodes = graph?.nodes || [];
  const found = (n) => (n ? { id: n.id } : null);
  const apps = nodes.filter((n) => n.kind === "application");
  const appNode = (key) => apps.find((n) => n.key === key) || apps.find((n) => !n.key && n.id === "application:" + key);
  // A process of one application, preferring the one in the named application when
  // two runtimes draw the same process id.
  const processOf = (app, pid, version) => {
    const all = nodes.filter((n) => n.kind === "process" && n.processId === pid && (version === undefined || n.version === version));
    const home = appNode(app);
    return all.find((n) => home && n.application === home.id) || all[0] || null;
  };
  switch (kind) {
    case "application":
      return found(appNode(rest));
    case "process": {
      const slash = rest.indexOf("/");
      return slash < 0 ? null : found(processOf(rest.slice(0, slash), rest.slice(slash + 1)));
    }
    case "definition": {
      const slash = rest.indexOf("/"), at = rest.lastIndexOf("@");
      if (slash < 0 || at < slash) return null;
      const app = rest.slice(0, slash), pid = rest.slice(slash + 1, at), v = Number(rest.slice(at + 1));
      // Drawn as its own node only where more than one runtime holds it; otherwise it
      // is the process node of that version.
      const def = nodes.find((n) => n.id === `definition:${pid}:${v}`);
      if (def) return { id: def.id };
      const same = processOf(app, pid, v);
      if (same) return { id: same.id };
      const other = processOf(app, pid);
      return other ? { id: other.id, near: true } : null;
    }
    case "worker":
      return found(nodes.find((n) => n.kind === "worker" && n.name === rest) || nodes.find((n) => n.id === "unresolved:worker:" + rest));
    case "decision":
      return found(nodes.find((n) => n.id === kid));
  }
  return null;
}
