# Changelog

## [0.5.2](https://github.com/GlueOps/gluelb/compare/v0.5.1...v0.5.2) (2026-12-24)


### Documentation

* add an upgrade section for edges ([#38](https://github.com/GlueOps/gluelb/issues/38)) ([b5192a1](https://github.com/GlueOps/gluelb/commit/b5192a17cffd196bf5644adcc94c2d991421b8e5))

## [0.5.1](https://github.com/GlueOps/gluelb/compare/v0.5.0...v0.5.1) (2026-12-24)


### Documentation

* list the tested network plugins and the setting Cilium needs ([#36](https://github.com/GlueOps/gluelb/issues/36)) ([648659c](https://github.com/GlueOps/gluelb/commit/648659c53093a01d34d983a3f07d410adbaf7563))

## [0.5.0](https://github.com/GlueOps/gluelb/compare/v0.4.0...v0.5.0) (2026-12-24)


### Features

* route hostnames behind a CDN and bare domains with a DNS record ([#34](https://github.com/GlueOps/gluelb/issues/34)) ([9953f76](https://github.com/GlueOps/gluelb/commit/9953f761cf191c52bc6e52bc0ce7999098537b0f))

## [0.4.0](https://github.com/GlueOps/gluelb/compare/v0.3.0...v0.4.0) (2026-12-24)


### Features

* let edges push their metrics over OTLP ([#32](https://github.com/GlueOps/gluelb/issues/32)) ([4d3fcfb](https://github.com/GlueOps/gluelb/commit/4d3fcfb24b0d91d1c46728dcf36271c95e3be919))


### Documentation

* add an overview, custom domains and a note on latency ([#31](https://github.com/GlueOps/gluelb/issues/31)) ([48d0a38](https://github.com/GlueOps/gluelb/commit/48d0a38f7076a2a97f14382d4977cc38a6b47201))

## [0.3.0](https://github.com/GlueOps/gluelb/compare/v0.2.1...v0.3.0) (2026-12-24)


### Features

* add an OpenTofu module for the edges' DNS on Route53 ([#28](https://github.com/GlueOps/gluelb/issues/28)) ([8f68bbd](https://github.com/GlueOps/gluelb/commit/8f68bbd8c6529ff8d8ea1cff7ec761e2a9fdf541))


### Documentation

* add a quick start for edges ([fd7c12c](https://github.com/GlueOps/gluelb/commit/fd7c12c7607b62955e84e5303defc0d2629f7f04))
* generate the chart and module references ([#30](https://github.com/GlueOps/gluelb/issues/30)) ([bc6b34f](https://github.com/GlueOps/gluelb/commit/bc6b34f23853bb036e2e0178323b42ca336922c6))
* let release-please update the versions in the docs ([d6c6cc5](https://github.com/GlueOps/gluelb/commit/d6c6cc5ff78ef53c682b770312a6081889311c40))
* make the quick start safe to run again ([5f4ce24](https://github.com/GlueOps/gluelb/commit/5f4ce2423f666eb5ccf9f333596f43dd010c6e43))

## [0.2.1](https://github.com/GlueOps/gluelb/compare/v0.2.0...v0.2.1) (2026-12-24)


### Bug Fixes

* pin the images the release build runs, and apply Alpine's security fixes ([6dda7e9](https://github.com/GlueOps/gluelb/commit/6dda7e918563afc6b81363892baf294ef5985f9c))

## [0.2.0](https://github.com/GlueOps/gluelb/compare/v0.1.0...v0.2.0) (2026-12-24)


### Features

* limit connections on ports 80 and 7000 ([758971e](https://github.com/GlueOps/gluelb/commit/758971ecefac51e06d8e77cb6d2d7e20853aa7ab))
* warn when allowDomains names something inside the edge zone ([a385dd8](https://github.com/GlueOps/gluelb/commit/a385dd8e848c5d05cb4271304529a40d77605989))


### Bug Fixes

* read the hostname annotation of external-dns v0.22 and later ([4d21554](https://github.com/GlueOps/gluelb/commit/4d21554bb26cb43c86b97a6b83e14de69e8272b5))


### Documentation

* automatic failover with Route53 health checks ([1fd8d32](https://github.com/GlueOps/gluelb/commit/1fd8d32a3c091413fb324150c2db689f12aeed69))
* correct the measured failover time ([0d04bc1](https://github.com/GlueOps/gluelb/commit/0d04bc1fd2ed7978edf19659a16c697204ef957d))


### Miscellaneous Chores

* leave our own image to release-please ([54f014d](https://github.com/GlueOps/gluelb/commit/54f014dfe09b1eb5153a78a49ebbb7abcfdf44c6))
* merge docs/failover ([536d289](https://github.com/GlueOps/gluelb/commit/536d2892ce5b985c34daa3a7741a232ad4166ad7))

## 0.1.0 (2026-12-23)


### Features

* add GlueLB, public HTTPS for LoadBalancer Services through shared edges ([7f8e811](https://github.com/GlueOps/gluelb/commit/7f8e811b501f1f66eab9304cfa269ba17b354474))
* add prometheus metrics and a load test ([bb91f23](https://github.com/GlueOps/gluelb/commit/bb91f23e97ebca0f3326bcb77edbfe5df62d923f))
* check the edge setup at startup ([4b1a98d](https://github.com/GlueOps/gluelb/commit/4b1a98d31f2327025a10df484093f2b59a50e962))
* get the edge certificate automatically ([aae3f5c](https://github.com/GlueOps/gluelb/commit/aae3f5c94cad8fa7bd5fe688407dd45c2401b571))
* run an edge with docker compose, resolver included ([18022b5](https://github.com/GlueOps/gluelb/commit/18022b551ba138cf368314bcc4f488574a472227))


### Documentation

* add a complete example and several edges on one vm ([68f1c28](https://github.com/GlueOps/gluelb/commit/68f1c281cd6fcf7b16da5551da38371ab9a40ad6))
* move running an edge and metrics out of the readme ([7b30874](https://github.com/GlueOps/gluelb/commit/7b308745b44cf098b32d141fc15b787f7a7576e9))
* say what has been tested on real servers ([e170881](https://github.com/GlueOps/gluelb/commit/e1708815439798eb78dae9ddcf6989f76f41a69a))


### Miscellaneous Chores

* update the dns library and track go images with renovate ([f9de71c](https://github.com/GlueOps/gluelb/commit/f9de71c5e0651ee637ffee3b97ec48f9a9dd707d))


### Code Refactoring

* simplify the header between edge and agent ([334838f](https://github.com/GlueOps/gluelb/commit/334838fceb4042a25a07fa8c6d722b098507e55f))


### Tests

* count refused clusters only after the edges restarted ([24c6840](https://github.com/GlueOps/gluelb/commit/24c68401ef1964a276973d65c507bc9f0f4aa8db))
* make sure the test clusters' dns has its settings ([4d54755](https://github.com/GlueOps/gluelb/commit/4d547550989f318d184f555d32452164dca37570))
* number the end-to-end scripts in the order they run ([ce06348](https://github.com/GlueOps/gluelb/commit/ce063489bf1c143cf529e756a5ed355e812d1e8d))


### Continuous Integration

* add tests, release-please and image and chart publishing ([0e3efb1](https://github.com/GlueOps/gluelb/commit/0e3efb1accb1116b634d98537957c3b5efc3a93e))
* keep go libraries between runs ([0d36aab](https://github.com/GlueOps/gluelb/commit/0d36aabe2f5ade11e8c53a29aa47135aa694c138))


### Dependencies

* update go to 1.27, kubernetes to 0.38 and x/crypto to 0.62 ([6d949ce](https://github.com/GlueOps/gluelb/commit/6d949ce398d45dea016050c7a288f41a9bc35a20))
