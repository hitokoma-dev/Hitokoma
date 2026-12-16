// A sign-in link carries its token after the #, the one part of an address a browser never
// sends. This hands the token to the button's form and takes it out of the address bar,
// so it isn't left in the history either.
const token = new URLSearchParams(location.hash.slice(1)).get("t");
if (token) {
  document.getElementById("token").value = token;
  document.getElementById("no-link").hidden = true;
  const withLink = document.getElementById("with-link");
  withLink.hidden = false;
  history.replaceState(null, "", location.pathname);
  withLink.querySelector("button").focus();
}
