// world-atlas ships its outlines as JSON with no types. The kit bundles this one file
// into hitokoma/map (esbuild's JSON loader).
declare module "world-atlas/countries-110m.json" {
  import type { Topology } from "topojson-specification";

  const atlas: Topology;
  export default atlas;
}
