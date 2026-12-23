# Changelog

## 0.1.0 (2026-12-23)


### Features

* add GlueLB, public HTTPS for LoadBalancer Services through shared edges ([0401573](https://github.com/GlueOps/gluelb/commit/0401573d8e35597e20535037fe11d8538a075712))
* add GlueLB, public HTTPS for LoadBalancer Services through shared edges ([7f8e811](https://github.com/GlueOps/gluelb/commit/7f8e811b501f1f66eab9304cfa269ba17b354474))
* add prometheus metrics and a load test ([bb91f23](https://github.com/GlueOps/gluelb/commit/bb91f23e97ebca0f3326bcb77edbfe5df62d923f))
* check the edge setup at startup ([4b1a98d](https://github.com/GlueOps/gluelb/commit/4b1a98d31f2327025a10df484093f2b59a50e962))
* get the edge certificate automatically ([aae3f5c](https://github.com/GlueOps/gluelb/commit/aae3f5c94cad8fa7bd5fe688407dd45c2401b571))
* run an edge with docker compose, resolver included ([18022b5](https://github.com/GlueOps/gluelb/commit/18022b551ba138cf368314bcc4f488574a472227))


### Documentation

* add a complete example and several edges on one vm ([68f1c28](https://github.com/GlueOps/gluelb/commit/68f1c281cd6fcf7b16da5551da38371ab9a40ad6))
* move running an edge and metrics out of the readme ([b167b77](https://github.com/GlueOps/gluelb/commit/b167b7702c30d6a3c8e7a006f46ca919647cc54f))
* move running an edge and metrics out of the readme ([7b30874](https://github.com/GlueOps/gluelb/commit/7b308745b44cf098b32d141fc15b787f7a7576e9))
* say what has been tested on real servers ([e170881](https://github.com/GlueOps/gluelb/commit/e1708815439798eb78dae9ddcf6989f76f41a69a))


### Miscellaneous Chores

* keep the organisation's renovate settings ([6742e91](https://github.com/GlueOps/gluelb/commit/6742e91aac58fad054d342524ff91ca122d9136e))
* merge chore/dependency-updates into docs/split-readme ([4746f91](https://github.com/GlueOps/gluelb/commit/4746f91ab0be5e324552ba092aabf78c66ffa005))
* merge docs/split-readme into test/tidy-up ([e2b66db](https://github.com/GlueOps/gluelb/commit/e2b66dbe38c2a1fcd42de7ae0b85f599f22e16d2))
* update the dns library and add renovate rules ([f911bf5](https://github.com/GlueOps/gluelb/commit/f911bf55dbca7e9bee249e15d0ac4f1e54e17b83))
* update the dns library and track go images with renovate ([f9de71c](https://github.com/GlueOps/gluelb/commit/f9de71c5e0651ee637ffee3b97ec48f9a9dd707d))


### Code Refactoring

* simplify the header between edge and agent ([f492b3a](https://github.com/GlueOps/gluelb/commit/f492b3a93bbb894e573c0151f39dd62626b159a1))
* simplify the header between edge and agent ([334838f](https://github.com/GlueOps/gluelb/commit/334838fceb4042a25a07fa8c6d722b098507e55f))


### Tests

* count refused clusters only after the edges restarted ([24c6840](https://github.com/GlueOps/gluelb/commit/24c68401ef1964a276973d65c507bc9f0f4aa8db))
* make sure the test clusters' dns has its settings ([4d54755](https://github.com/GlueOps/gluelb/commit/4d547550989f318d184f555d32452164dca37570))
* number the end-to-end scripts in the order they run ([7163a2b](https://github.com/GlueOps/gluelb/commit/7163a2b6c32295d72ff592ea18cd69079305be36))
* number the end-to-end scripts in the order they run ([ce06348](https://github.com/GlueOps/gluelb/commit/ce063489bf1c143cf529e756a5ed355e812d1e8d))


### Continuous Integration

* add tests, release-please and image and chart publishing ([0e3efb1](https://github.com/GlueOps/gluelb/commit/0e3efb1accb1116b634d98537957c3b5efc3a93e))
* keep go libraries between runs ([6728c04](https://github.com/GlueOps/gluelb/commit/6728c045536d7dd8a43ed832cfb9306a762bd4aa))
* keep go libraries between runs ([0d36aab](https://github.com/GlueOps/gluelb/commit/0d36aabe2f5ade11e8c53a29aa47135aa694c138))


### Dependencies

* update go to 1.27, kubernetes to 0.38 and x/crypto to 0.62 ([6d949ce](https://github.com/GlueOps/gluelb/commit/6d949ce398d45dea016050c7a288f41a9bc35a20))
