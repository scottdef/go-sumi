# Vendored: Apache ECharts 5.4.3

`echarts.min.js` comes from go-echarts-assets
(https://go-echarts.github.io/go-echarts-assets/assets/echarts.min.js), the
build go-echarts v2.7.3 points at. Its version string is 5.4.3.

- sha256 `987554a0014ad7be585eccc91c4329d050b40c2c0ebd2e8ec84adca82c0eb843`
- 1,024,695 bytes
- `NOTICE` and `LICENSE` come from apache/echarts at tag 5.4.3. The LICENSE
  covers the bundled zrender, tslib and d3 code.

sumi embeds these three files and serves the script at `/echarts.min.js` on
the UI origin, so charts never reach a CDN. `charts_test.go` pins the hash:
to upgrade, replace all three files and update the hash in the test.
