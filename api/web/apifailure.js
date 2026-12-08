// What a failed request is reported as.
//
// Every failure this server answers carries its reason under "error", or a list of
// problems the caller renders itself. An answer with neither was not written by this
// server's handlers: a proxy, an ingress or a firewall in front answered in its place,
// with a page of its own. That page is the only thing on the wire that says who
// answered and why, and dropping it left "HTTP 404" on the screen with nothing to
// tell a refused import from a route the proxy never passed on.

// TEXT_LIMIT caps the answer shown: a proxy's error page can run to kilobytes, and
// the first lines are the ones that name it.
const TEXT_LIMIT = 300;

// answerText is the readable text of an answer that is not JSON, or "" when there
// is none. Markup is read as a browser would read it and never inserted anywhere:
// DOMParser runs no script and loads nothing.
export function answerText(data) {
  if (typeof data !== "string" || !data.trim()) return "";
  const page = new DOMParser().parseFromString(data, "text/html");
  page.querySelectorAll("script, style, noscript").forEach((el) => el.remove());
  // Block elements end a line in the page and nothing in textContent: without the
  // space a title and the paragraph under it read as one word.
  page.querySelectorAll("title, h1, h2, h3, p, div, li, br, hr, center").forEach((el) => el.after(" "));
  const text = ((page.documentElement && page.documentElement.textContent) || "").replace(/\s+/g, " ").trim();
  return text.length > TEXT_LIMIT ? text.slice(0, TEXT_LIMIT) + "…" : text;
}

// isForeignAnswer says whether a failure's body is not one this server's handlers
// write: text or markup instead of JSON, or nothing at all.
export function isForeignAnswer(body) {
  return body == null || typeof body === "string";
}

// failureMessage is the message of a failed request: the server's reason; without
// one, the status and whatever text the answer carried; and the status alone only
// when the answer was empty. statusText is empty over HTTP/2, which carries no
// reason phrase, so the number stands in for it.
export function failureMessage(res, data) {
  if (data && data.error) return data.error;
  const text = answerText(data);
  if (text) return `HTTP ${res.status}: ${text}`;
  return res.statusText || `HTTP ${res.status}`;
}
