// Makes the animals in assets/faces from the web app's drawings, so both apps
// show the same ones. Run it after changing web/src/looks.tsx:
//
//   bun desktop/assets/faces.mjs
//
// The colours and the eyes are left open. src/faces.rs fills them in.
import { writeFileSync } from "node:fs";
import { createElement } from "../../web/node_modules/react";
import { renderToStaticMarkup } from "../../web/node_modules/react-dom/server";
import { Hatchling } from "../../web/src/looks.tsx";

const marks = { "black 30": "DEEP", "white 42": "LIGHT", "white 32": "GLOW", "black 22": "SHADE" };

for (const look of ["chick", "owl", "penguin", "dino", "peacock", "rooster", "octopus", "turtle"]) {
  let svg = renderToStaticMarkup(createElement(Hatchling, { role: { id: look, look, color: "amber" } }));
  const id = /radialGradient id="([^"]+)"/.exec(svg)[1];
  svg = svg
    .replaceAll(id, "body")
    .replace(/<svg [^>]*>/, '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">')
    .replace(/color-mix\(in oklab, #ffb52e, (\w+ \d+)%\)/g, (_, how) => marks[how] ?? `missing ${how}`)
    .replace(/style="stop-color:([^";]+);?"/g, 'stop-color="$1"')
    .replaceAll("#ffb52e", "COLOR")
    .replace(/<g class="eyes">.*?<\/g><\/g>/, (eyes) => {
      const [, x, y, r] = /<circle cx="([\d.]+)" cy="([\d.]+)" r="([\d.]+)"/.exec(eyes);
      return `<!--eyes ${y} ${32 - x} ${r}-->`;
    })
    .replace(/ class="[^"]*"/g, "");
  if (/missing|color-mix|style=|eyes">/.test(svg) || !svg.includes("<!--eyes")) throw new Error(`${look}: ${svg}`);
  writeFileSync(new URL(`faces/${look}.svg`, import.meta.url), svg + "\n");
}
