// Builds the page kit into internal/kit/dist/v1/, which the Go program embeds and serves
// at /kit/v1/. Pages import kit modules by bare name; the frame's import map points each
// name at a file here. Run with `npm run build -w kit` (or `make kit`).
import { createHash } from "node:crypto";
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import zlib from "node:zlib";
import { build } from "esbuild";

// Pinned: cjs() lists React's exports by loading React, and its dev and prod builds differ.
process.env.NODE_ENV = "production";

const require = createRequire(import.meta.url);
const kitDir = import.meta.dirname;
const modules = path.join(kitDir, "..", "node_modules");
const gen = path.join(kitDir, ".gen");
const dist = path.join(kitDir, "..", "internal", "kit", "dist");
const out = path.join(dist, "v1");

fs.rmSync(dist, { recursive: true, force: true });
fs.rmSync(gen, { recursive: true, force: true });
fs.mkdirSync(gen, { recursive: true });
fs.mkdirSync(path.join(out, "fonts"), { recursive: true });

// React ships CommonJS, so `export *` can't name its exports. Generate explicit ones.
function cjs(mod, file) {
  const names = Object.keys(require(mod)).filter(
    (k) => k !== "default" && /^[A-Za-z_$][\w$]*$/.test(k),
  );
  const p = path.join(gen, file);
  fs.writeFileSync(
    p,
    `import * as M from "${mod}";\nexport default M;\nexport const { ${names.join(", ")} } = M;\n`,
  );
  return p;
}

// ES-module packages re-export as-is.
function esm(mod, file) {
  const p = path.join(gen, file);
  fs.writeFileSync(p, `export * from "${mod}";\n`);
  return p;
}

const src = (f) => path.join(kitDir, "src", f);

// What a page writes -> [output file name, entry source].
const kit = {
  react: ["react", cjs("react", "react.js")],
  "react/jsx-runtime": ["jsx-runtime", cjs("react/jsx-runtime", "jsx-runtime.js")],
  "react-dom/client": ["react-dom-client", cjs("react-dom/client", "react-dom-client.js")],
  recharts: ["recharts", esm("recharts", "recharts.js")],
  "@tanstack/react-table": ["tanstack-table", esm("@tanstack/react-table", "tanstack-table.js")],
  "lucide-react": ["lucide", esm("lucide-react", "lucide.js")],
  hitokoma: ["hitokoma", src("hitokoma.tsx")],
  "hitokoma/blocks": ["blocks", src("blocks.tsx")],
  // Its own module: only pages that draw a map download the country outlines.
  "hitokoma/map": ["map", src("map.tsx")],
  "@/lib/utils": ["utils", src("lib/utils.ts")],
};
for (const c of [
  "card",
  "button",
  "badge",
  "table",
  "tabs",
  "select",
  "input",
  "separator",
  "alert",
]) {
  kit[`@/components/ui/${c}`] = [`ui-${c}`, src(`ui/${c}.tsx`)];
}

const result = await build({
  absWorkingDir: path.join(kitDir, ".."), // metafile paths are relative to the repo root
  entryPoints: Object.fromEntries(Object.values(kit)),
  outdir: out,
  bundle: true,
  splitting: true, // one shared React instance across all kit modules
  format: "esm",
  platform: "browser",
  target: "es2022",
  minify: true,
  jsx: "automatic",
  // Every module's name carries a hash of its content, so a changed module gets a new
  // address and no browser keeps an old copy: the kit is cached as immutable.
  entryNames: "[name]-[hash]",
  chunkNames: "chunks/[name]-[hash]",
  define: { "process.env.NODE_ENV": '"production"' },
  metafile: true,
  logLevel: "warning",
});

// The names each module exports, from esbuild's metafile. The Go compiler checks every
// named import in a page against these, so a typo is a compile error, not a blank page.
const root = path.join(kitDir, "..");
const outputOf = {}; // entry source -> its output file, relative to the repository's root
for (const [file, meta] of Object.entries(result.metafile.outputs)) {
  if (meta.entryPoint && file.endsWith(".js")) outputOf[path.resolve(root, meta.entryPoint)] = file;
}
const exports = {};
const importmap = { imports: {} };
for (const [spec, [, source]] of Object.entries(kit)) {
  const file = outputOf[source];
  if (!file) throw new Error(`no output for ${spec} (${source})`);
  exports[spec] = [...result.metafile.outputs[file].exports].sort();
  importmap.imports[spec] = `/kit/v1/${path.relative(out, path.join(root, file))}`;
}

fs.copyFileSync(
  path.join(modules, "@tailwindcss", "browser", "dist", "index.global.js"),
  path.join(out, "tailwind.js"),
);
// The fonts, Latin only, each with its licence. Geist and Geist Mono are the look of every
// style. A browser downloads a font only when a page's text uses it.
const fonts = [
  // [package, file in its files/, served name, family, weights]
  ["geist", "geist-latin-wght-normal.woff2", "geist", "Geist Variable", "100 900"],
  [
    "geist-mono",
    "geist-mono-latin-wght-normal.woff2",
    "geist-mono",
    "Geist Mono Variable",
    "100 900",
  ],
];
let fontFaces = "";
for (const [pkg, file, name, family, weights] of fonts) {
  const dir = path.join(modules, "@fontsource-variable", pkg);
  fs.copyFileSync(path.join(dir, "files", file), path.join(out, "fonts", `${name}.woff2`));
  const licence = family.replace(/ Variable$/, "").replaceAll(" ", "");
  fs.copyFileSync(path.join(dir, "LICENSE"), path.join(out, "fonts", `LICENSE-${licence}.txt`));
  fontFaces += `@font-face{font-family:"${family}";font-style:normal;font-display:swap;font-weight:${weights};src:url(fonts/${name}.woff2) format("woff2")}\n`;
}
fs.writeFileSync(path.join(out, "fonts.css"), fontFaces);

// The licences of everything the kit carries, as their own texts: the packages esbuild
// bundled (from its metafile), Tailwind's browser build and the fonts, which are copied.
// Their licences ask that the notice travel with every copy, and the hub is a copy.
const carried = new Set([
  "@tailwindcss/browser",
  ...fonts.map(([pkg]) => `@fontsource-variable/${pkg}`),
]);
for (const input of Object.keys(result.metafile.inputs)) {
  const at = input.lastIndexOf("node_modules/");
  if (at < 0) continue;
  const parts = input.slice(at + "node_modules/".length).split("/");
  carried.add(parts[0].startsWith("@") ? `${parts[0]}/${parts[1]}` : parts[0]);
}
const MIT = `MIT License

Copyright (c) HOLDER

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`;
let licences =
  "The page kit carries these packages. Each is used under its own licence, given here in full.\n";
for (const name of [...carried].sort()) {
  const dir = path.join(modules, name);
  const pkg = JSON.parse(fs.readFileSync(path.join(dir, "package.json"), "utf8"));
  const file = fs.readdirSync(dir).find((f) => /^(licen[cs]e|copying)(\.|$)/i.test(f));
  let text;
  if (file) {
    text = fs.readFileSync(path.join(dir, file), "utf8").replaceAll("\r\n", "\n").trim();
  } else if (pkg.license === "MIT") {
    // A few packages name their licence and ship no text of it. MIT's text is fixed but
    // for the holder, who is the package's author.
    const author = typeof pkg.author === "string" ? pkg.author : pkg.author?.name;
    if (!author) throw new Error(`${name} has no licence file and names no author`);
    text = MIT.replace("HOLDER", author);
  } else {
    throw new Error(`${name} (${pkg.license}) has no licence file: its licence can't be passed on`);
  }
  licences += `\n${"=".repeat(78)}\n${pkg.name} ${pkg.version} (${pkg.license})\n${"=".repeat(78)}\n\n${text}\n`;
}
fs.writeFileSync(path.join(out, "LICENSES.txt"), licences);
fs.copyFileSync(src("theme.css"), path.join(out, "theme.css"));
// The styles' name carries a hash of their content, like the modules', so a browser never
// pairs new blocks with an old stylesheet. kit.json tells the hub the name.
const styles = fs.readFileSync(src("styles.css"));
const stylesName = `styles-${createHash("sha256").update(styles).digest("hex").slice(0, 8).toUpperCase()}.css`;
fs.writeFileSync(path.join(out, stylesName), styles);
fs.writeFileSync(path.join(out, "kit.json"), `${JSON.stringify({ styles: stylesName })}\n`);
fs.writeFileSync(path.join(out, "importmap.json"), `${JSON.stringify(importmap, null, 2)}\n`);
fs.writeFileSync(path.join(out, "exports.json"), `${JSON.stringify(exports)}\n`);

// Size report: everything a first visit could download.
let raw = 0;
let gz = 0;
const sizes = [];
for (const f of fs.readdirSync(out, { recursive: true })) {
  const p = path.join(out, f);
  if (!fs.statSync(p).isFile() || f === "LICENSES.txt") continue; // no page downloads that
  const b = fs.readFileSync(p);
  raw += b.length;
  const z = zlib.gzipSync(b).length;
  gz += z;
  sizes.push([f, z]);
}
sizes.sort((a, b) => b[1] - a[1]);
const kb = (n) => `${(n / 1024).toFixed(0)} KB`;
console.log(`kit v1: ${Object.keys(kit).length} modules, ${kb(raw)} raw, ${kb(gz)} gzipped`);
console.log(
  `largest (gzipped): ${sizes
    .slice(0, 4)
    .map(([f, z]) => `${f} ${kb(z)}`)
    .join(", ")}`,
);
