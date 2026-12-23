# Changelog

## [4.0.3](https://github.com/launchdarkly/ldcli/compare/v4.0.2...v4.0.3) (2026-12-23)


### Bug Fixes

* **login:** replace a saved token that the API rejects (REL-17854) ([#1123](https://github.com/launchdarkly/ldcli/issues/1123)) ([644c49b](https://github.com/launchdarkly/ldcli/commit/644c49b3eaa49e657ac3ed3927abdc9b9ffa23de))
* update Go dependencies and minimatch ([#824](https://github.com/launchdarkly/ldcli/issues/824)) ([67223fb](https://github.com/launchdarkly/ldcli/commit/67223fb37fd32eff25b7c5f5637dfa9fdc83c9a6))

## [4.0.2](https://github.com/launchdarkly/ldcli/compare/v4.0.1...v4.0.2) (2026-12-17)


### Bug Fixes

* **release:** build single-platform Docker images so the manifest step works ([#1114](https://github.com/launchdarkly/ldcli/issues/1114)) ([1782f59](https://github.com/launchdarkly/ldcli/commit/1782f5931afaef92e99a0ae0b97ff27c8a1ac0db))

## [4.0.1](https://github.com/launchdarkly/ldcli/compare/v4.0.0...v4.0.1) (2026-12-17)


### Bug Fixes

* **sync:** build the sync package for Windows ([#1110](https://github.com/launchdarkly/ldcli/issues/1110)) ([a7ceb34](https://github.com/launchdarkly/ldcli/commit/a7ceb34987e36b222fb251a0c4bec783e9bf9f83))
* **sync:** drop the draft-API note from the link runtime hint ([#1112](https://github.com/launchdarkly/ldcli/issues/1112)) ([f440ef9](https://github.com/launchdarkly/ldcli/commit/f440ef9aa816c32be3910d7ee4c27442439cd6e9))

## [4.0.0](https://github.com/launchdarkly/ldcli/compare/v3.16.0...v4.0.0) (2026-12-15)


### ⚠ BREAKING CHANGES

* The production spec removed the "Release policies (beta)" tag. The release-policies-beta command group no longer exists.
* The production spec renames or removes some API tags. The ai-configs, views-beta, holdouts-beta, release-pipelines-beta, and releases-beta command groups are replaced by agent-control, views, holdouts, and release-pipelines-deprecated. The contexts command group no longer has the delete-instances, list-instances, and search-instances commands.

### Features

* add observability commands to query logs, traces, aggregations, and keys ([#986](https://github.com/launchdarkly/ldcli/issues/986)) ([a34441c](https://github.com/launchdarkly/ldcli/commit/a34441c5afaeb6e7f12797999d335b1e4bfc0fdd))
* sync the OpenAPI spec with the production spec ([#963](https://github.com/launchdarkly/ldcli/issues/963)) ([43c3ede](https://github.com/launchdarkly/ldcli/commit/43c3ede6a2b95cd4c5e4d1628a4348a277ad2034))
* sync the OpenAPI spec with the production spec (EMSR-2795) ([#1031](https://github.com/launchdarkly/ldcli/issues/1031)) ([85f30b2](https://github.com/launchdarkly/ldcli/commit/85f30b27b98fc56a964eaae06067f420f918051d))
* **sync:** [AIC-4063] make sync link easier to use → default the map when the select is a string (3/5) ([#1071](https://github.com/launchdarkly/ldcli/issues/1071)) ([b9ad6ed](https://github.com/launchdarkly/ldcli/commit/b9ad6ed0175bfea243ec1c7b68a3447d62fb33c3))
* **sync:** [AIC-4063] make sync link easier to use → infer the format from the file extension (1/5) ([#1070](https://github.com/launchdarkly/ldcli/issues/1070)) ([689b3a3](https://github.com/launchdarkly/ldcli/commit/689b3a37f8445aed503987b8e2322153260195ae))
* **sync:** [AIC-4063] make sync link easier to use → remove the --format flag (2/5) ([#1072](https://github.com/launchdarkly/ldcli/issues/1072)) ([a555806](https://github.com/launchdarkly/ldcli/commit/a55580694983bc9d593e5cf87aad0fcd53ad7b81))
* **sync:** add projection and problem core ([#987](https://github.com/launchdarkly/ldcli/issues/987)) ([bcc8d30](https://github.com/launchdarkly/ldcli/commit/bcc8d3080a98ce8943196b77cce7e6dbaf557b5d))
* **sync:** add source descriptor storage ([#993](https://github.com/launchdarkly/ldcli/issues/993)) ([73fb6bc](https://github.com/launchdarkly/ldcli/commit/73fb6bcca702a7112184f15a6fd3112df4d2bca8))
* **sync:** add the adapter core and the Markdown adapter ([#988](https://github.com/launchdarkly/ldcli/issues/988)) ([3b2d454](https://github.com/launchdarkly/ldcli/commit/3b2d45408c5e64b701040c15301324a145d532d3))
* **sync:** add the link commands ([#998](https://github.com/launchdarkly/ldcli/issues/998)) ([86172ef](https://github.com/launchdarkly/ldcli/commit/86172ef59054d381a25146cd53b4612fcb612e29))
* **sync:** add the Python adapter ([#991](https://github.com/launchdarkly/ldcli/issues/991)) ([51fc687](https://github.com/launchdarkly/ldcli/commit/51fc6877fc834ea91a19840a6c2b079c19034d26))
* **sync:** add the structured document adapters ([#989](https://github.com/launchdarkly/ldcli/issues/989)) ([9931fc1](https://github.com/launchdarkly/ldcli/commit/9931fc164be02f7f67407d3988af35a8e9028191))
* **sync:** add the TypeScript and JavaScript adapters ([#992](https://github.com/launchdarkly/ldcli/issues/992)) ([9754d1e](https://github.com/launchdarkly/ldcli/commit/9754d1e581eb097f972054fb5d3ea9a31550ecde))
* **sync:** compile and publish repository sources ([#994](https://github.com/launchdarkly/ldcli/issues/994)) ([6c2332b](https://github.com/launchdarkly/ldcli/commit/6c2332b74a94b751ddd986a02bd2ba819fd4044a))
* **sync:** create a missing config and variation from link --upsert ([#1028](https://github.com/launchdarkly/ldcli/issues/1028)) ([e53bd3e](https://github.com/launchdarkly/ldcli/commit/e53bd3e21531e3eba38fedbd55e14f82aba06d0f))
* **sync:** detach descriptor-backed sources ([#1003](https://github.com/launchdarkly/ldcli/issues/1003)) ([ecb3854](https://github.com/launchdarkly/ldcli/commit/ecb3854e6d9af306d6810052b964d23003dd47a8))
* **sync:** integrate repository sources with planning and link ([#995](https://github.com/launchdarkly/ldcli/issues/995)) ([3cef726](https://github.com/launchdarkly/ldcli/commit/3cef7260a472a324658bddd5e98598579cedc2e1))
* **sync:** let link ask for its target and preview with --dry-run ([8bc6ab4](https://github.com/launchdarkly/ldcli/commit/8bc6ab49227c8acf25b11849e83f5d83b2ee8bac))
* **sync:** let link ask for its target and preview with --dry-run (Blitz II 2/12) ([#1089](https://github.com/launchdarkly/ldcli/issues/1089)) ([8bc6ab4](https://github.com/launchdarkly/ldcli/commit/8bc6ab49227c8acf25b11849e83f5d83b2ee8bac))
* **sync:** list the values of a file that a link can select (Blitz II 12/12) ([#1099](https://github.com/launchdarkly/ldcli/issues/1099)) ([f36421e](https://github.com/launchdarkly/ldcli/commit/f36421e2e3f23725b8539717fde09f760c46a13c))
* **sync:** prepare repository source links ([#997](https://github.com/launchdarkly/ldcli/issues/997)) ([c979aad](https://github.com/launchdarkly/ldcli/commit/c979aada4f8c273da8190d147c596581abbe9a29))
* **sync:** send the repository source in an LD-Sync-Source header (AIC-3974) ([#1043](https://github.com/launchdarkly/ldcli/issues/1043)) ([6d2aaeb](https://github.com/launchdarkly/ldcli/commit/6d2aaebb88f74f11a2bc2f3b9e26cde97050ee04))
* **sync:** skip variations that LaunchDarkly owns (AIC-3901) ([#1032](https://github.com/launchdarkly/ldcli/issues/1032)) ([efb0776](https://github.com/launchdarkly/ldcli/commit/efb07766d07777a51facf748d3f5168d727ffd5d))
* **sync:** sync YAML block scalars and textwrap.dedent literals (Blitz II 6/12) ([#1093](https://github.com/launchdarkly/ldcli/issues/1093)) ([a2bdf79](https://github.com/launchdarkly/ldcli/commit/a2bdf796fe4e11c98ed779a803e1ff2ad0fe6231))


### Bug Fixes

* override react-router-dom to 7.18.2 (GHSA-337j-9hxr-rhxg, GHSA-wrjc-x8rr-h8h6) ([5881285](https://github.com/launchdarkly/ldcli/commit/58812859531e688ee22c1de56e9d170686abcc58))
* override react-router-dom to 7.18.2 in dev-server UI ([#825](https://github.com/launchdarkly/ldcli/issues/825)) ([5881285](https://github.com/launchdarkly/ldcli/commit/58812859531e688ee22c1de56e9d170686abcc58))
* show an empty GET response as no resource found (EMSR-2795) ([#1036](https://github.com/launchdarkly/ldcli/issues/1036)) ([9b9f5c5](https://github.com/launchdarkly/ldcli/commit/9b9f5c5bb60344b3c5dd7bae0909773a89519586))
* **simple-english:** make the Stop hook ask for a rewrite ([#1065](https://github.com/launchdarkly/ldcli/issues/1065)) ([b78f48a](https://github.com/launchdarkly/ldcli/commit/b78f48a905247f437a18c79cd95f521519d7c08e))
* **sync:** [AIC-4063] make sync link easier to use → make link and pull errors say what to do (4/5) ([#1069](https://github.com/launchdarkly/ldcli/issues/1069)) ([bbb13d1](https://github.com/launchdarkly/ldcli/commit/bbb13d1febec8e8a9695b807a525002ed91dca40))
* **sync:** [AIC-4063] make sync link easier to use → say that --model-config-key takes a key (5/5) ([#1074](https://github.com/launchdarkly/ldcli/issues/1074)) ([80ec648](https://github.com/launchdarkly/ldcli/commit/80ec6488b272f63d221b257befc63aedc237fd9c))
* **sync:** [AIC-4082] let Enter check variations in the sync picker ([#1080](https://github.com/launchdarkly/ldcli/issues/1080)) ([3c528c8](https://github.com/launchdarkly/ldcli/commit/3c528c88312ee2d2d70d7a6f1277461cfc51a1e6))
* **sync:** [TBD] explain when two variations share a source with different owners ([#1051](https://github.com/launchdarkly/ldcli/issues/1051)) ([b3a7033](https://github.com/launchdarkly/ldcli/commit/b3a7033e3b82422994551b09238b31241dfa8434))
* **sync:** accept an empty remote manifest without a format version ([#1025](https://github.com/launchdarkly/ldcli/issues/1025)) ([44c0b72](https://github.com/launchdarkly/ldcli/commit/44c0b72d2c672e976cba2b72f0203f3aed2f7b0c))
* **sync:** ask on a first link and say when a conflict flag has no effect (Blitz II 9/12) ([#1096](https://github.com/launchdarkly/ldcli/issues/1096)) ([3054b94](https://github.com/launchdarkly/ldcli/commit/3054b94f4999ecd542f537d430968bc34e625fde))
* **sync:** check the model in prompt files at plan time (AIC-3647) ([#1062](https://github.com/launchdarkly/ldcli/issues/1062)) ([06a3637](https://github.com/launchdarkly/ldcli/commit/06a36370eb92b74c90e86ed8b005aabbc024b24b))
* **sync:** do not push a code-owned resource over a newer LaunchDarkly version ([#1087](https://github.com/launchdarkly/ldcli/issues/1087)) ([268a472](https://github.com/launchdarkly/ldcli/commit/268a47228bce7d7f943dd14d979fe0622556d4a8))
* **sync:** drop formatVersion from the sync manifest API ([#1026](https://github.com/launchdarkly/ldcli/issues/1026)) ([f4dd373](https://github.com/launchdarkly/ldcli/commit/f4dd3730d9b0b7517081af4cf51b06e6979a06ee))
* **sync:** honor a hand edit to a descriptor and attach to a linked variation (Blitz II 3/12) ([#1090](https://github.com/launchdarkly/ldcli/issues/1090)) ([145082a](https://github.com/launchdarkly/ldcli/commit/145082a89e6358bba7a6788df44eee3d0b8b5e4e))
* **sync:** keep descriptor metadata out of the remote manifest ([#1027](https://github.com/launchdarkly/ldcli/issues/1027)) ([8c5df53](https://github.com/launchdarkly/ldcli/commit/8c5df53d16f81fd23e4fa8ef825b99b551b0895f))
* **sync:** let link --upsert create a tool or skill under the default setting ([#1042](https://github.com/launchdarkly/ldcli/issues/1042)) ([90e200f](https://github.com/launchdarkly/ldcli/commit/90e200f584607d01e6f049f9294ba047c04a7b12))
* **sync:** name the missing permission when a push gets a 403 ([#1076](https://github.com/launchdarkly/ldcli/issues/1076)) ([3443ef6](https://github.com/launchdarkly/ldcli/commit/3443ef62431e9a293da637fcb43f50ed8697d930))
* **sync:** name the variation and descriptor when a linked source file is missing (AIC-4038) ([#1058](https://github.com/launchdarkly/ldcli/issues/1058)) ([86b963e](https://github.com/launchdarkly/ldcli/commit/86b963edbccee3017bf9242327737c67f9686871))
* **sync:** pull the change of another working copy instead of pushing over it (Blitz II 8/12) ([#1095](https://github.com/launchdarkly/ldcli/issues/1095)) ([7354a0d](https://github.com/launchdarkly/ldcli/commit/7354a0d6be88c9cef1eb6b1ed24000ffbfa1530c))
* **sync:** refuse a pull that changes an unlinked agent and write multi-line strings as triple-quoted (Blitz II 7/12) ([#1094](https://github.com/launchdarkly/ldcli/issues/1094)) ([758e8f1](https://github.com/launchdarkly/ldcli/commit/758e8f1d6a0cf0c08f0a39eaec31f37097333a5a))
* **sync:** refuse a tool create without a schema and retry a rate limited request (Blitz II 4/12) ([#1091](https://github.com/launchdarkly/ldcli/issues/1091)) ([5eef3d0](https://github.com/launchdarkly/ldcli/commit/5eef3d05b3f2b6e2a1fbf8938b4b5c15058a9806))
* **sync:** refuse to push an empty linked prompt (AIC-4038) ([#1057](https://github.com/launchdarkly/ldcli/issues/1057)) ([8c83ccf](https://github.com/launchdarkly/ldcli/commit/8c83ccf351d503f5345bd102affb14860eb4e36b))
* **sync:** say what to change when a value is read-only or a selector misses (Blitz II 5/12) ([#1092](https://github.com/launchdarkly/ldcli/issues/1092)) ([2d3ba75](https://github.com/launchdarkly/ldcli/commit/2d3ba75a8a1f4f4e1a67dcf42f9f5d8e9d15f5c1))
* **sync:** say what watch, detach, add, and a push do, and name an unknown role (Blitz II 1/12) ([#1088](https://github.com/launchdarkly/ldcli/issues/1088)) ([c0d4e17](https://github.com/launchdarkly/ldcli/commit/c0d4e17c2b95584d4aa8e69a20bbd77d7641596d))
* **sync:** show a loading line while a picker fetches its first page ([#1075](https://github.com/launchdarkly/ldcli/issues/1075)) ([c8338ca](https://github.com/launchdarkly/ldcli/commit/c8338ca9528b82d3173b0b1787d13bd00722c7a2))
* **sync:** show the file text in the diff of a pull or a linked push (Blitz II 10/12) ([#1097](https://github.com/launchdarkly/ldcli/issues/1097)) ([63e1c72](https://github.com/launchdarkly/ldcli/commit/63e1c723ec0aa6e4b9d8b5c5918551d67191dc78))
* **sync:** stop an attach early when the project has no tools or skills (AIC-3646) ([#1044](https://github.com/launchdarkly/ldcli/issues/1044)) ([8e8ed40](https://github.com/launchdarkly/ldcli/commit/8e8ed405d2ddc376a57401b79056b2b67171cbb9))
* **sync:** take the default project from the configuration ([#1077](https://github.com/launchdarkly/ldcli/issues/1077)) ([f0c03cf](https://github.com/launchdarkly/ldcli/commit/f0c03cf521ad4a323b5a3215c8c6a7990d659a28))
* **sync:** wrap the notes and the plan rows in a narrow terminal (Blitz II 11/12) ([#1098](https://github.com/launchdarkly/ldcli/issues/1098)) ([c1aed0e](https://github.com/launchdarkly/ldcli/commit/c1aed0e37142ccf9a35d3b3533f81552a1fd1796))

## [3.16.0](https://github.com/launchdarkly/ldcli/compare/v3.15.0...v3.16.0) (2026-11-02)


### Features

* add the create flags of sync prompts add ([#954](https://github.com/launchdarkly/ldcli/issues/954)) ([afd238e](https://github.com/launchdarkly/ldcli/commit/afd238e674405abd2f26c35a3b465775cd315e3b))
* add the experiment-orchestrator custom agent to aws-devops-agent setup ([#972](https://github.com/launchdarkly/ldcli/issues/972)) ([66a30c6](https://github.com/launchdarkly/ldcli/commit/66a30c6e3b0c3b1e1ca76d516bd5c3335550ad36))

## [3.15.0](https://github.com/launchdarkly/ldcli/compare/v3.14.0...v3.15.0) (2026-10-28)


### Features

* add --full-setup to aws-devops-agent setup ([#981](https://github.com/launchdarkly/ldcli/issues/981)) ([80c34f4](https://github.com/launchdarkly/ldcli/commit/80c34f4066455d054d8339b8d5e544c061ae4d2d))
* add target flags to sync prompts and read sync flags only from the command line ([#938](https://github.com/launchdarkly/ldcli/issues/938)) ([4118820](https://github.com/launchdarkly/ldcli/commit/411882050117948829ea6f5526fbd0521189a7d3))
* add the create flags of sync tools add and sync skills add ([#951](https://github.com/launchdarkly/ldcli/issues/951)) ([607cff3](https://github.com/launchdarkly/ldcli/commit/607cff39d15f6d4b87f069cb2c756c0f15231e79))
* add the experimentation-orchestration skill to the agent space in setup ([#970](https://github.com/launchdarkly/ldcli/issues/970)) ([7f64717](https://github.com/launchdarkly/ldcli/commit/7f64717749b364003f697819eb0d9e6392b47a71))
* add the sync all, sync tools, and sync skills commands ([#949](https://github.com/launchdarkly/ldcli/issues/949)) ([883daa8](https://github.com/launchdarkly/ldcli/commit/883daa8db5ac8e16465c7790dc91331bc37d3f69))
* add tools and skills from LaunchDarkly ([#947](https://github.com/launchdarkly/ldcli/issues/947)) ([1232485](https://github.com/launchdarkly/ldcli/commit/1232485196f62d7ba3f56d4a1b47e1c0a0f2455b))
* allow the MCP tools that the experimentation skill needs ([#971](https://github.com/launchdarkly/ldcli/issues/971)) ([a31fe9a](https://github.com/launchdarkly/ldcli/commit/a31fe9a53c573b944da18efbb10bd3039a97a1f0))
* apply tool and skill rows in a sync ([#941](https://github.com/launchdarkly/ldcli/issues/941)) ([1f87d67](https://github.com/launchdarkly/ldcli/commit/1f87d67c1c09d7d8d13a58e33a846abc4d22a96e))
* ask for an AWS profile and region when the default credentials fail ([#967](https://github.com/launchdarkly/ldcli/issues/967)) ([1ecd2fe](https://github.com/launchdarkly/ldcli/commit/1ecd2fe2a3cd55e8756504f6f5b93d676d81ef7b))
* create a prompt variation from the content of an add ([#953](https://github.com/launchdarkly/ldcli/issues/953)) ([79a9fd7](https://github.com/launchdarkly/ldcli/commit/79a9fd713329c5afbdf8cf1282a87dd12d140480))
* create a tool or a skill from the content of an add ([#950](https://github.com/launchdarkly/ldcli/issues/950)) ([ace984d](https://github.com/launchdarkly/ldcli/commit/ace984de57b55777e786b0e2772bf64b6bf9d668))
* create skills during sync, and read again after a 409 on create ([#940](https://github.com/launchdarkly/ldcli/issues/940)) ([af1a2fa](https://github.com/launchdarkly/ldcli/commit/af1a2fa15bf9856f5db2f3713b02d47caa1b0119))
* **dev-server:** send UI analytics through the local server ([#855](https://github.com/launchdarkly/ldcli/issues/855)) ([60c22da](https://github.com/launchdarkly/ldcli/commit/60c22da3694b805b04b0460441f87e5dcb0be684))
* keep unused tools and skills, and detach any resource kind ([#946](https://github.com/launchdarkly/ldcli/issues/946)) ([36eb777](https://github.com/launchdarkly/ldcli/commit/36eb777cabfbcb65eb487d01619dbb729e82a0a4))
* plan standalone tool and skill rows by sync scope ([#939](https://github.com/launchdarkly/ldcli/issues/939)) ([6ebe04f](https://github.com/launchdarkly/ldcli/commit/6ebe04f45c8936a5efba3af0ba6cfc7ec4269690))
* Re-land local flag overrides using dev server, with filter reset fix ([#851](https://github.com/launchdarkly/ldcli/issues/851)) ([c9b4bd5](https://github.com/launchdarkly/ldcli/commit/c9b4bd563013fc24c24723ec8158ff34b21c5e6c))
* route sync, add, and detach by scope ([#948](https://github.com/launchdarkly/ldcli/issues/948)) ([3599292](https://github.com/launchdarkly/ldcli/commit/3599292d263afc597071674ca6b5c8fc7a77cc91))
* show a compact sync plan and add a --diff flag ([#937](https://github.com/launchdarkly/ldcli/issues/937)) ([0dab833](https://github.com/launchdarkly/ldcli/commit/0dab8330c0ab5330c7f3d53bd9efadd41bb374c8))
* show the aws-devops-agent command in the help; update setup messages ([#978](https://github.com/launchdarkly/ldcli/issues/978)) ([87a3fa0](https://github.com/launchdarkly/ldcli/commit/87a3fa00eb6b5215bd92e612b4fc5bd22671beaa))
* turn on elevated actions in aws-devops-agent setup ([#980](https://github.com/launchdarkly/ldcli/issues/980)) ([6b4c8bc](https://github.com/launchdarkly/ldcli/commit/6b4c8bc68c7f6f1c934b40f1560ee1d43b33b05e))


### Bug Fixes

* **analytics:** detect AI agents from the variables that they set ([#859](https://github.com/launchdarkly/ldcli/issues/859)) ([a8a5a6f](https://github.com/launchdarkly/ldcli/commit/a8a5a6f3c52e07da205d2e03c2c1825adaf8e37b))
* exclude expanded tools from prompt diffs ([#957](https://github.com/launchdarkly/ldcli/issues/957)) ([438c0d1](https://github.com/launchdarkly/ldcli/commit/438c0d19d538018ba24e697d20bf848a1ba3014d))
* give each agent space its own LaunchDarkly MCP server ([#968](https://github.com/launchdarkly/ldcli/issues/968)) ([f5f0f3d](https://github.com/launchdarkly/ldcli/commit/f5f0f3d33b4df9b7aad819c2561e5e63825c3e55))
* hide the aws-devops-agent command ([#958](https://github.com/launchdarkly/ldcli/issues/958)) ([a6d1132](https://github.com/launchdarkly/ldcli/commit/a6d1132d52813281360806a6a9318d73bb7267ff))
* keep the last 12 characters of the space ID in the MCP server name ([#979](https://github.com/launchdarkly/ldcli/issues/979)) ([2586bad](https://github.com/launchdarkly/ldcli/commit/2586bad3d743a09b5cd804665a0ab3e5acd93596))
* plan a tool or skill row when a variation newly references it ([#945](https://github.com/launchdarkly/ldcli/issues/945)) ([5430136](https://github.com/launchdarkly/ldcli/commit/543013679fd2ab8817dea5a665edcf17441a93cd))
* register one OAuth MCP server for each AWS account ([#983](https://github.com/launchdarkly/ldcli/issues/983)) ([5308e01](https://github.com/launchdarkly/ldcli/commit/5308e0105814e954739174837b5b918f1c1b24bf))
* remove only the Beta suffix from resource names in generated command names ([#964](https://github.com/launchdarkly/ldcli/issues/964)) ([ea45797](https://github.com/launchdarkly/ldcli/commit/ea4579735d9682166a0be7a825ebf6b686cdb297))
* show the tools of the LaunchDarkly MCP server in status ([#961](https://github.com/launchdarkly/ldcli/issues/961)) ([5c92290](https://github.com/launchdarkly/ldcli/commit/5c922906e678bc2d6eefa4cd1c0a84b2d0777435))

## [3.14.0](https://github.com/launchdarkly/ldcli/compare/v3.13.0...v3.14.0) (2026-10-21)


### Features

* ask which agent space to use and confirm the setup plan ([#922](https://github.com/launchdarkly/ldcli/issues/922)) ([6cda377](https://github.com/launchdarkly/ldcli/commit/6cda377888cf46a88a55835707945f7fb4101881))
* offer to run aws sso login when SSO credentials expire ([#919](https://github.com/launchdarkly/ldcli/issues/919)) ([0f8b02b](https://github.com/launchdarkly/ldcli/commit/0f8b02b056210772ff03715d604e72260ea5ed2e))
* plan the AWS setup steps ([#928](https://github.com/launchdarkly/ldcli/issues/928)) ([80173e2](https://github.com/launchdarkly/ldcli/commit/80173e2c9681d6f2f814a7735cc979f0361c524c))
* read agent space ownership and operator app state ([#927](https://github.com/launchdarkly/ldcli/issues/927)) ([3b4933e](https://github.com/launchdarkly/ldcli/commit/3b4933eb1fbc0cf965cc31795955842fb7887a54))
* run the setup plan ([#921](https://github.com/launchdarkly/ldcli/issues/921)) ([4d0ea53](https://github.com/launchdarkly/ldcli/commit/4d0ea539eb5204600529dc2c9598ac4845ca9cf4))
* show names and states in the plaintext status output ([#920](https://github.com/launchdarkly/ldcli/issues/920)) ([4d695a6](https://github.com/launchdarkly/ldcli/commit/4d695a6cc75707a890f8d72becb104d75133bd6c))


### Bug Fixes

* find the association of this AWS account, not of another account ([#932](https://github.com/launchdarkly/ldcli/issues/932)) ([3139370](https://github.com/launchdarkly/ldcli/commit/313937088e6a649746cdc20569a56fdde9825dc5))

## [3.13.0](https://github.com/launchdarkly/ldcli/compare/v3.12.0...v3.13.0) (2026-10-21)


### Features

* add AWS DevOps Agent regions and send the API version ([#925](https://github.com/launchdarkly/ldcli/issues/925)) ([bbbb33c](https://github.com/launchdarkly/ldcli/commit/bbbb33c8963f07a53bd292b1b35798c644610f44))
* Add ldcli aws-devops-agent setup ([#847](https://github.com/launchdarkly/ldcli/issues/847)) ([b818ae4](https://github.com/launchdarkly/ldcli/commit/b818ae4f75f75ed9a9e226ea0aa9cb6a09fc9c21))
* Add local flag overrides using dev server ([#837](https://github.com/launchdarkly/ldcli/issues/837)) ([6c1740f](https://github.com/launchdarkly/ldcli/commit/6c1740f8932352cdc2696e7aee20dfef676abfac))
* improve AWS credential errors ([#918](https://github.com/launchdarkly/ldcli/issues/918)) ([ba627f2](https://github.com/launchdarkly/ldcli/commit/ba627f2ddde0938a078cbbafb4d403387fbc620a))
* serve the FDv2 client-side protocol from the dev server ([#764](https://github.com/launchdarkly/ldcli/issues/764)) ([1ec30e1](https://github.com/launchdarkly/ldcli/commit/1ec30e159bcf0e27641fa8f268001ee1fbb2a3db))
* **sync:** add prompt reference workspaces ([#817](https://github.com/launchdarkly/ldcli/issues/817)) ([040479a](https://github.com/launchdarkly/ldcli/commit/040479a73715d5cd34c61559bd632162e08145a3))
* **sync:** add scriptable prompt commands ([#854](https://github.com/launchdarkly/ldcli/issues/854)) ([771608c](https://github.com/launchdarkly/ldcli/commit/771608c4894e2df7a1f471fb82c74e6cf2e38231))
* **sync:** add searchable attachment API foundation ([#839](https://github.com/launchdarkly/ldcli/issues/839)) ([ef8ffb0](https://github.com/launchdarkly/ldcli/commit/ef8ffb03e8b2e59914d3a13cc95ccf5fc256f1a9))
* **sync:** add the prompt sync command ([#814](https://github.com/launchdarkly/ldcli/issues/814)) ([9c9183e](https://github.com/launchdarkly/ldcli/commit/9c9183e0905a1f3c21c13383935e9d55236375b9))
* **sync:** attach tools and skills to variations ([#841](https://github.com/launchdarkly/ldcli/issues/841)) ([94512ad](https://github.com/launchdarkly/ldcli/commit/94512adfa8a83ec7a69a67c3007a9dcafdf492ea))
* **sync:** bootstrap prompt workspaces ([#812](https://github.com/launchdarkly/ldcli/issues/812)) ([c64ed62](https://github.com/launchdarkly/ldcli/commit/c64ed62e8c8eb43983f6fa8ce08b5ccc60620a2e))
* **sync:** establish prompt sync foundations ([#810](https://github.com/launchdarkly/ldcli/issues/810)) ([568dff6](https://github.com/launchdarkly/ldcli/commit/568dff64bbee5b02bf19aa230951ca8910d3e22f))
* **sync:** keep each working copy's baseline in sync.lock ([#856](https://github.com/launchdarkly/ldcli/issues/856)) ([22dd44d](https://github.com/launchdarkly/ldcli/commit/22dd44d48fe79e1bd503511a3eb04c25e32f7d10))
* **sync:** link and detach prompt resources ([#819](https://github.com/launchdarkly/ldcli/issues/819)) ([dfd82b2](https://github.com/launchdarkly/ldcli/commit/dfd82b25883f4ae6ee53072e5fc1c14f94669a1c))
* **sync:** orchestrate prompt synchronization ([#820](https://github.com/launchdarkly/ldcli/issues/820)) ([dfbfa1b](https://github.com/launchdarkly/ldcli/commit/dfbfa1b55b6bf59a090d19fbd95cbe42de1b871a))
* **sync:** persist local prompt workspaces ([#811](https://github.com/launchdarkly/ldcli/issues/811)) ([f0155d5](https://github.com/launchdarkly/ldcli/commit/f0155d58e876915bbf2f56ad1bcf41a4bf30a938))
* **sync:** persist manifests in LaunchDarkly ([#852](https://github.com/launchdarkly/ldcli/issues/852)) ([b16faca](https://github.com/launchdarkly/ldcli/commit/b16faca3f4f457a3e1fefb6129d3a5e1ac2eba7f))
* **sync:** persist prompt sync manifests ([#818](https://github.com/launchdarkly/ldcli/issues/818)) ([d70eb9e](https://github.com/launchdarkly/ldcli/commit/d70eb9e62c155df8ee2bc60d97cda425dabf8c61))
* **sync:** reconcile prompt variation changes ([#813](https://github.com/launchdarkly/ldcli/issues/813)) ([f9365cf](https://github.com/launchdarkly/ldcli/commit/f9365cf000a320acfdc7ecd7e7d6af82f522c894))
* **sync:** reconcile variation attachments ([#840](https://github.com/launchdarkly/ldcli/issues/840)) ([a112461](https://github.com/launchdarkly/ldcli/commit/a11246118a54960fee7d8d4214d5674dad6f1586))
* **sync:** render attachment-aware review output ([#842](https://github.com/launchdarkly/ldcli/issues/842)) ([c154f79](https://github.com/launchdarkly/ldcli/commit/c154f7970297a083c59be97f0405b131357dd60a))
* **sync:** restore missing files and archive only with detach --archive ([#857](https://github.com/launchdarkly/ldcli/issues/857)) ([d755910](https://github.com/launchdarkly/ldcli/commit/d7559107cdba2fe0be0dc0ada73ee18b1e2176fc))
* tell agents to write in Simple English, with hooks ([#833](https://github.com/launchdarkly/ldcli/issues/833)) ([c3e9c0f](https://github.com/launchdarkly/ldcli/commit/c3e9c0f2389794ab799a4c408c759003e9c835e0))


### Bug Fixes

* Add local flag overrides using dev server ([#837](https://github.com/launchdarkly/ldcli/issues/837)) ([#850](https://github.com/launchdarkly/ldcli/issues/850)) ([9197f92](https://github.com/launchdarkly/ldcli/commit/9197f925f3ce12da4eb7864a0644451d12977788))
* **deps:** revert @launchpad-ui/core to 0.49.22 for React 18 compatibility ([#901](https://github.com/launchdarkly/ldcli/issues/901)) ([7b9d207](https://github.com/launchdarkly/ldcli/commit/7b9d2077f30bc795316f304dacdf2d6a22418442))
* **dev-server:** cap request bodies and retain at most 10k debug events ([#846](https://github.com/launchdarkly/ldcli/issues/846)) ([e381109](https://github.com/launchdarkly/ldcli/commit/e381109a8e37fa0b614e5073245e92f0aebc0a0c))
* **dev-server:** listen on 127.0.0.1 by default ([#845](https://github.com/launchdarkly/ldcli/issues/845)) ([1854c86](https://github.com/launchdarkly/ldcli/commit/1854c86853a06f0690958c2494e2bc70a7f5311b))
* **security:** build with Go 1.26.10 for eMudhra intermediate distrust ([#933](https://github.com/launchdarkly/ldcli/issues/933)) ([e057555](https://github.com/launchdarkly/ldcli/commit/e05755526aa9b9a38c5024c6b865af6bc8cb38a8))
* **sync:** confirm destructive watch actions ([#835](https://github.com/launchdarkly/ldcli/issues/835)) ([6b2fb00](https://github.com/launchdarkly/ldcli/commit/6b2fb00c60ad271edb7f23f7c995e706266bdc82))
* **sync:** guarantee prompt fingerprint convergence ([#836](https://github.com/launchdarkly/ldcli/issues/836)) ([be3865f](https://github.com/launchdarkly/ldcli/commit/be3865f9090bd92cb06f9d6a7f5ca82fee265b52))
* **sync:** safely clean unreferenced attachments ([#843](https://github.com/launchdarkly/ldcli/issues/843)) ([6b5be42](https://github.com/launchdarkly/ldcli/commit/6b5be421d198cb6adb1092cfc9e600e5f65129ef))

## [3.12.0](https://github.com/launchdarkly/ldcli/compare/v3.11.0...v3.12.0) (2026-09-19)


### Features

* add command to check for updates ([#706](https://github.com/launchdarkly/ldcli/issues/706)) ([bebc758](https://github.com/launchdarkly/ldcli/commit/bebc7589d751d96315eab8af6a30d2ab8a1778c7))
* **dev-server:** add --sdk-init-timeout flag to control SDK init timeout ([#801](https://github.com/launchdarkly/ldcli/issues/801)) ([34eef80](https://github.com/launchdarkly/ldcli/commit/34eef80aaff72e24ecd80e49fa4cd38a3b7a5cd0))


### Bug Fixes

* pass allowed methods to CORS middleware ([#670](https://github.com/launchdarkly/ldcli/issues/670)) ([945917d](https://github.com/launchdarkly/ldcli/commit/945917d0cafa90ead0c0e4ce9bde8099473d8243))
* redact access token in config command output ([#787](https://github.com/launchdarkly/ldcli/issues/787)) ([41caa77](https://github.com/launchdarkly/ldcli/commit/41caa77e0a3224f5b91a471b60b16c226a666f21))

## [3.11.0](https://github.com/launchdarkly/ldcli/compare/v3.10.0...v3.11.0) (2026-08-22)


### Features

* **setup:** Add new wizard `setup` command to the CLI ([#776](https://github.com/launchdarkly/ldcli/issues/776)) ([af9301d](https://github.com/launchdarkly/ldcli/commit/af9301daf34951f32e491cb4f6778446058f0c9a))


### Bug Fixes

* **deps:** resolve HIGH & CRITICAL Dependabot alerts ([#777](https://github.com/launchdarkly/ldcli/issues/777)) ([72f321c](https://github.com/launchdarkly/ldcli/commit/72f321c1bc743db868b86d8252815cf64a10d792))


### Performance Improvements

* Speed up dev server startup (two flavors: parallelism and streaming) ([#739](https://github.com/launchdarkly/ldcli/issues/739)) ([285d0db](https://github.com/launchdarkly/ldcli/commit/285d0dbf384ee574ca43334c43c986dfcde831e2))

## [3.10.0](https://github.com/launchdarkly/ldcli/compare/v3.9.0...v3.10.0) (2026-08-05)


### Features

* **symbols:** derive the upload endpoint from --base-uri ([#773](https://github.com/launchdarkly/ldcli/issues/773)) ([f8ee593](https://github.com/launchdarkly/ldcli/commit/f8ee593562104296ba673166df53a689685d49c4))

## [3.9.0](https://github.com/launchdarkly/ldcli/compare/v3.8.0...v3.9.0) (2026-08-05)


### Features

* **symbols:** key Android uploads by R8's map id, and upload dSYMs from an Xcode build ([#769](https://github.com/launchdarkly/ldcli/issues/769)) ([e361fa6](https://github.com/launchdarkly/ldcli/commit/e361fa6a2f651bbff90dcc9f8b5995470693d463))

## [3.8.0](https://github.com/launchdarkly/ldcli/compare/v3.7.0...v3.8.0) (2026-08-01)


### Features

* **symbols:** build the R8 mapping index in the CLI ([#768](https://github.com/launchdarkly/ldcli/issues/768)) ([8693730](https://github.com/launchdarkly/ldcli/commit/8693730eb9930ad5a55626ad82dfc7a6316d934a))
* **symbols:** zero-config Android uploads, and gzip what an upload sends ([#767](https://github.com/launchdarkly/ldcli/issues/767)) ([edcf301](https://github.com/launchdarkly/ldcli/commit/edcf3018f84e6b3c48e0e749eda5f5a5c18898a8))

## [3.7.0](https://github.com/launchdarkly/ldcli/compare/v3.6.0...v3.7.0) (2026-07-31)


### Features

* **symbols:** skip uploading symbols LaunchDarkly already has ([#765](https://github.com/launchdarkly/ldcli/issues/765)) ([5dfc7a7](https://github.com/launchdarkly/ldcli/commit/5dfc7a717f43cf21ed03c8d4ff2be5e6631668cf))

## [3.6.0](https://github.com/launchdarkly/ldcli/compare/v3.5.0...v3.6.0) (2026-07-28)


### Features

* **symbols:** upload Java/Kotlin sources with R8 mappings (--include-sources) ([#758](https://github.com/launchdarkly/ldcli/issues/758)) ([a303f6c](https://github.com/launchdarkly/ldcli/commit/a303f6c7baaa4fdd7a798822bc9730401a5bc412))

## [3.5.0](https://github.com/launchdarkly/ldcli/compare/v3.4.0...v3.5.0) (2026-07-28)


### Features

* **symbols:** upload Swift/ObjC sources with dSYMs (--include-sources) ([#757](https://github.com/launchdarkly/ldcli/issues/757)) ([67a0092](https://github.com/launchdarkly/ldcli/commit/67a00921787522059a05a57bc0ab691920e5411a))

## [3.4.0](https://github.com/launchdarkly/ldcli/compare/v3.3.0...v3.4.0) (2026-07-27)


### Features

* **symbols:** add Flutter (Dart AOT) symbol upload (--type flutter) ([#756](https://github.com/launchdarkly/ldcli/issues/756)) ([b372e2b](https://github.com/launchdarkly/ldcli/commit/b372e2ba9cc66db4630ed48a16ecc9ac01f18fb5))

## [3.3.0](https://github.com/launchdarkly/ldcli/compare/v3.2.0...v3.3.0) (2026-07-23)


### Features

* **symbols:** Apple dSYM upload (dsymmap) ([#747](https://github.com/launchdarkly/ldcli/issues/747)) ([1d5553f](https://github.com/launchdarkly/ldcli/commit/1d5553f2d172da1717dc39bf8727d7450fb2da45))

## [3.2.0](https://github.com/launchdarkly/ldcli/compare/v3.1.0...v3.2.0) (2026-07-20)


### Features

* **symbols:** add `symbols upload` command for React Native + Android symbols ([#745](https://github.com/launchdarkly/ldcli/issues/745)) ([8dae666](https://github.com/launchdarkly/ldcli/commit/8dae666d28c22068ba0b068adbc3f87804ef92e7))

## [3.1.0](https://github.com/launchdarkly/ldcli/compare/v3.0.4...v3.1.0) (2026-07-10)


### Features

* [FD-5561] implement FDv2 polling endpoint GET /sdk/poll ([#701](https://github.com/launchdarkly/ldcli/issues/701)) ([8a1cda1](https://github.com/launchdarkly/ldcli/commit/8a1cda1be133629b820005ad62f507c17ad17a00))
* [FD-5562] Adding FDv2 Stream endpoint support in the dev server ([#703](https://github.com/launchdarkly/ldcli/issues/703)) ([ff8c116](https://github.com/launchdarkly/ldcli/commit/ff8c1167de8c80163afaf9b05f07af58c575fa82))
* add whoami command ([#657](https://github.com/launchdarkly/ldcli/issues/657)) ([d2cca65](https://github.com/launchdarkly/ldcli/commit/d2cca6573edae7d174831cb20eb1a707da04069e))
* support React Native sourcemaps in sourcemaps upload ([#735](https://github.com/launchdarkly/ldcli/issues/735)) ([e41a87f](https://github.com/launchdarkly/ldcli/commit/e41a87fb47c6bbb00fa7eb33eda5eb630a5661e2))


### Bug Fixes

* prevent subcommands from showing root-level commands in help output ([#730](https://github.com/launchdarkly/ldcli/issues/730)) ([ca49101](https://github.com/launchdarkly/ldcli/commit/ca49101740c24be673c002a1752001ea48528a95))
* **REL-13522:** convert kebab-case query params to camelCase ([#705](https://github.com/launchdarkly/ldcli/issues/705)) ([98700e4](https://github.com/launchdarkly/ldcli/commit/98700e4f94f8c2fa90c227e8831e967a6360260d))
* update install-hooks target to use pre-commit install ([#731](https://github.com/launchdarkly/ldcli/issues/731)) ([424147f](https://github.com/launchdarkly/ldcli/commit/424147fea6bd6818e4c2ba5bbc99afb35dd4744c))

## [3.0.4](https://github.com/launchdarkly/ldcli/compare/v3.0.3...v3.0.4) (2026-04-21)


### Bug Fixes

* noop to trigger release please ([#696](https://github.com/launchdarkly/ldcli/issues/696)) ([7db5e7d](https://github.com/launchdarkly/ldcli/commit/7db5e7dd8175a0abea60d83a7ea31ed846257d14))

## [3.0.3](https://github.com/launchdarkly/ldcli/compare/v3.0.2...v3.0.3) (2026-04-17)


### Bug Fixes

* tolerate missing *.zip in gh release upload ([#693](https://github.com/launchdarkly/ldcli/issues/693)) ([c016748](https://github.com/launchdarkly/ldcli/commit/c016748968b9bfcb5511b99d314aa0307c4c7bc1))

## [3.0.2](https://github.com/launchdarkly/ldcli/compare/3.0.1...v3.0.2) (2026-04-17)


### Miscellaneous Chores

* align release-please state with v3.0.1 tag ([#691](https://github.com/launchdarkly/ldcli/issues/691)) ([314b18f](https://github.com/launchdarkly/ldcli/commit/314b18ff937937d67883a1ccef9834236613bea0))

## [3.0.0](https://github.com/launchdarkly/ldcli/compare/v2.2.0...v3.0.0) (2026-04-15)


### ⚠ BREAKING CHANGES

* agent-forward CLI — TTY-aware output, structured errors, --fields, table formatting [REL-12752] ([#660](https://github.com/launchdarkly/ldcli/issues/660))

### Features

* add --dry-run flag to toggle-on, toggle-off, and archive commands ([#677](https://github.com/launchdarkly/ldcli/issues/677)) ([ad4ab2d](https://github.com/launchdarkly/ldcli/commit/ad4ab2df38c31092182d7671471dbe545fe5a4b3))
* add --json flag as shorthand for --output json ([#656](https://github.com/launchdarkly/ldcli/issues/656)) ([65d1bc3](https://github.com/launchdarkly/ldcli/commit/65d1bc3bc173e270df20a950e180d8f17e9d5f5e))
* add --output markdown format ([#678](https://github.com/launchdarkly/ldcli/issues/678)) ([9872c28](https://github.com/launchdarkly/ldcli/commit/9872c28040407a7f9f81b5faf584f9428ad345d3))
* add hand-rolled get-sdk-active command for environments ([#671](https://github.com/launchdarkly/ldcli/issues/671)) ([b3c447b](https://github.com/launchdarkly/ldcli/commit/b3c447b00ccd8c56e7f1ccd26b1e408242a0bf49))
* add import project API endpoint ([#643](https://github.com/launchdarkly/ldcli/issues/643)) ([8623f37](https://github.com/launchdarkly/ldcli/commit/8623f37bce6c4030ffd7c4eb45c739bbf0a42991))
* agent-forward CLI — TTY-aware output, structured errors, --fields, table formatting [REL-12752] ([#660](https://github.com/launchdarkly/ldcli/issues/660)) ([ecf7705](https://github.com/launchdarkly/ldcli/commit/ecf77050a89f27eed20a5c1012a004c9940a905c))
* **REL-12753:** adding agent flag for agent telemetry ([#659](https://github.com/launchdarkly/ldcli/issues/659)) ([a7206fd](https://github.com/launchdarkly/ldcli/commit/a7206fd79b56c0a8cae19da0f97b810cb3de3b7e))
* **REL-12779:** Add a command to sign up that directs the user to the sign up page ([#665](https://github.com/launchdarkly/ldcli/issues/665)) ([2f0042f](https://github.com/launchdarkly/ldcli/commit/2f0042fcfb9b76c71116e6c1ca55973b06ffedee))


### Bug Fixes

* add permissions for release-please job ([#680](https://github.com/launchdarkly/ldcli/issues/680)) ([0f2645d](https://github.com/launchdarkly/ldcli/commit/0f2645d78666d327ec5723214c41d66ce34ecbc4))

## [Unreleased]

### ⚠ BREAKING CHANGES

* When stdout is not a TTY, the default `--output` format is now **json** instead of plaintext. Scripts that assumed plaintext when output was piped or redirected should set `LD_OUTPUT=plaintext`, run `ldcli config --set output plaintext`, or pass `--output plaintext` (or `--output json` explicitly if you want JSON regardless of TTY). You can also set **`FORCE_TTY`** or **`LD_FORCE_TTY`** to any non-empty value to keep plaintext as the default when stdout is not a TTY, without changing the saved `output` setting.
* Error responses now include `statusCode` (integer) and `suggestion` (string) fields in the JSON body. The `message` field for empty-body errors uses `http.StatusText` casing (e.g., `"Method Not Allowed"` instead of the previous `"method not allowed"`). If you parse error JSON from `ldcli`, update any assertions on the exact shape or casing.
* Plaintext list output for `flags`, `projects`, `environments`, `members`, and `segments` now renders as aligned tables instead of `* name (key)` bullets. Singular resources render as key-value blocks. If you parse plaintext output programmatically, switch to `--output json`.

## [2.2.0](https://github.com/launchdarkly/ldcli/compare/v2.1.0...v2.2.0) (2026-02-20)


### Features

* regenerate source code from latest OpenAPI spec ([#645](https://github.com/launchdarkly/ldcli/issues/645)) ([98a4d5b](https://github.com/launchdarkly/ldcli/commit/98a4d5be283a2a1f7780d97fc639309349716993))

## [2.1.0](https://github.com/launchdarkly/ldcli/compare/v2.0.1...v2.1.0) (2026-02-03)


### Features

* import project ([#636](https://github.com/launchdarkly/ldcli/issues/636)) ([4d945b6](https://github.com/launchdarkly/ldcli/commit/4d945b6cf93e809ee90d8f329e4ac0e25af00973))

## [2.0.1](https://github.com/launchdarkly/ldcli/compare/v2.0.0...v2.0.1) (2025-10-13)


### Bug Fixes

* Pin goreleaser-cross sha256 to Fix Publish Action ([#629](https://github.com/launchdarkly/ldcli/issues/629)) ([de9e630](https://github.com/launchdarkly/ldcli/commit/de9e630d48745c89238b7b8a2972304bb784b8f3))

## [2.0.0](https://github.com/launchdarkly/ldcli/compare/v1.18.0...v2.0.0) (2025-10-13)


### ⚠ BREAKING CHANGES

* LD OpenAPI spec update from 17.2.0 to 18.0.0 introduced breaking changes

### Miscellaneous Chores

* regenerate from LD OpenAPI spec representing client version 18.0.0 [EXPT-3347] ([#627](https://github.com/launchdarkly/ldcli/issues/627)) ([367c737](https://github.com/launchdarkly/ldcli/commit/367c737f23151090729093e8a699a74a7dbde9f4))

## [1.18.0](https://github.com/launchdarkly/ldcli/compare/v1.17.2...v1.18.0) (2025-09-30)


### Features

* view SDK events on ldcli dev server ([#596](https://github.com/launchdarkly/ldcli/issues/596)) ([cffa7ec](https://github.com/launchdarkly/ldcli/commit/cffa7ec0f13f3642710e4b66676d91d4f6ed6692))

## [1.17.2](https://github.com/launchdarkly/ldcli/compare/v1.17.1...v1.17.2) (2025-09-26)


### Bug Fixes

* Update codeowners ([#622](https://github.com/launchdarkly/ldcli/issues/622)) ([c24c804](https://github.com/launchdarkly/ldcli/commit/c24c80412cebccc9470e0014af1b36db6f17f267))

## [1.17.1](https://github.com/launchdarkly/ldcli/compare/v1.17.0...v1.17.1) (2025-09-15)


### Bug Fixes

* [FUN-983] Set CORS headers consistently for SDK & API cases ([#614](https://github.com/launchdarkly/ldcli/issues/614)) ([c05d3a5](https://github.com/launchdarkly/ldcli/commit/c05d3a570e6cacff5f525c34bdeb0ba47249e4eb))

## [1.17.0](https://github.com/launchdarkly/ldcli/compare/v1.16.4...v1.17.0) (2025-09-15)


### Features

* [FUN-984] Add favicon ([#616](https://github.com/launchdarkly/ldcli/issues/616)) ([92d63e2](https://github.com/launchdarkly/ldcli/commit/92d63e279f86da73ae303780e3e214bf1c95f160)), closes [#610](https://github.com/launchdarkly/ldcli/issues/610)
* Add favicon ([92d63e2](https://github.com/launchdarkly/ldcli/commit/92d63e279f86da73ae303780e3e214bf1c95f160))

## [1.16.4](https://github.com/launchdarkly/ldcli/compare/v1.16.3...v1.16.4) (2025-09-10)


### Bug Fixes

* Enhance flag search functionality to support quoted substrings ([#609](https://github.com/launchdarkly/ldcli/issues/609)) ([226a386](https://github.com/launchdarkly/ldcli/commit/226a3864ee354162d21cc2644f7fcd874f6f71a4))

## [1.16.3](https://github.com/launchdarkly/ldcli/compare/v1.16.2...v1.16.3) (2025-08-15)


### Bug Fixes

* Clarify --source flag refers to environment key ([#595](https://github.com/launchdarkly/ldcli/issues/595)) ([202484a](https://github.com/launchdarkly/ldcli/commit/202484a5d13b001f017e53f979b2eb1fb1414ecb))

## [1.16.2](https://github.com/launchdarkly/ldcli/compare/v1.16.1...v1.16.2) (2025-07-28)


### Bug Fixes

* [REL-8111] [rel-8111] investigate and fix ldcli returning zero error code on failure ([#589](https://github.com/launchdarkly/ldcli/issues/589)) ([1ff210e](https://github.com/launchdarkly/ldcli/commit/1ff210e79d08c8df7fb4cb4126d4af9c9afd56a9))

## [1.16.1](https://github.com/launchdarkly/ldcli/compare/v1.16.0...v1.16.1) (2025-07-28)


### Bug Fixes

* [REL-8702] fix flags get-status command ([#587](https://github.com/launchdarkly/ldcli/issues/587)) ([73468a0](https://github.com/launchdarkly/ldcli/commit/73468a06dbc55d43d7baac6349f370a866005613))

## [1.16.0](https://github.com/launchdarkly/ldcli/compare/v1.15.5...v1.16.0) (2025-07-14)


### Features

* Add CORS configuration to dev server API endpoints ([#575](https://github.com/launchdarkly/ldcli/issues/575)) ([d19bd6a](https://github.com/launchdarkly/ldcli/commit/d19bd6a485495f854fa182d114df9dfd588b73f2))

## [1.15.5](https://github.com/launchdarkly/ldcli/compare/v1.15.4...v1.15.5) (2025-07-07)


### Bug Fixes

* correct CORS header name for exposing `date` in dev-server ([#573](https://github.com/launchdarkly/ldcli/issues/573)) ([326c0de](https://github.com/launchdarkly/ldcli/commit/326c0def6bf16d0f2286fcfb013d9f24929c8d9a))

## [1.15.4](https://github.com/launchdarkly/ldcli/compare/v1.15.3...v1.15.4) (2025-06-17)


### Bug Fixes

* improve help text and add analytics ([#566](https://github.com/launchdarkly/ldcli/issues/566)) ([e1c2b40](https://github.com/launchdarkly/ldcli/commit/e1c2b409ccfc870039bab04b20411376c75bdc88))

## [1.15.3](https://github.com/launchdarkly/ldcli/compare/v1.15.2...v1.15.3) (2025-06-09)


### Bug Fixes

* **ci:** [FUN-804] docker login command ([#561](https://github.com/launchdarkly/ldcli/issues/561)) ([5698576](https://github.com/launchdarkly/ldcli/commit/569857675d6af0dbf40fd6a09b858bc5b68da3b2))

## [1.15.2](https://github.com/launchdarkly/ldcli/compare/v1.15.1...v1.15.2) (2025-06-05)


### Bug Fixes

* [IDE-1709] Another attempt at fixing ([#552](https://github.com/launchdarkly/ldcli/issues/552)) ([0573344](https://github.com/launchdarkly/ldcli/commit/05733444d04b8749d5e8aa533077ad1b2ac8bc4a))

## [1.15.1](https://github.com/launchdarkly/ldcli/compare/v1.15.0...v1.15.1) (2025-06-03)


### Bug Fixes

* [IDE-1709] Debug Release Please issues ([#550](https://github.com/launchdarkly/ldcli/issues/550)) ([0caa80c](https://github.com/launchdarkly/ldcli/commit/0caa80cf36fa3c40a38c0bb0ce11c5c23d2979e5))

## [1.15.0](https://github.com/launchdarkly/ldcli/compare/v1.14.0...v1.15.0) (2025-06-02)


### Features

* Add command for uploading frontend sourcemaps [OB-143] ([#531](https://github.com/launchdarkly/ldcli/issues/531)) ([398409c](https://github.com/launchdarkly/ldcli/commit/398409c1071add67c4b9f46a6d9c5941b69634df))


### Bug Fixes

* Delete overrides that are no longer relevant after a project is synced ([#544](https://github.com/launchdarkly/ldcli/issues/544)) ([e47fe05](https://github.com/launchdarkly/ldcli/commit/e47fe0511c14b1b4482170c2bb33db276160fa6c)), closes [#541](https://github.com/launchdarkly/ldcli/issues/541)

## [1.14.0](https://github.com/launchdarkly/ldcli/compare/v1.13.0...v1.14.0) (2025-05-23)


### Features

* remove-overrides on dev server ([#534](https://github.com/launchdarkly/ldcli/issues/534)) ([d10502a](https://github.com/launchdarkly/ldcli/commit/d10502a1611302bb227a9c0fec9d2ee30b3b89f8)), closes [#533](https://github.com/launchdarkly/ldcli/issues/533)


### Bug Fixes

* [FUN-800] Update action version ([#535](https://github.com/launchdarkly/ldcli/issues/535)) ([6083e8b](https://github.com/launchdarkly/ldcli/commit/6083e8bcf44a4019889927547f89b2abd8730fb3))

## [1.13.0](https://github.com/launchdarkly/ldcli/compare/v1.12.1...v1.13.0) (2025-04-15)


### Features

* Expose more detail in dev server errors [FUN-701] ([#522](https://github.com/launchdarkly/ldcli/issues/522)) ([553525a](https://github.com/launchdarkly/ldcli/commit/553525af0fef73cb362d0f7d4dd49052692fd102))

## [1.12.1](https://github.com/launchdarkly/ldcli/compare/v1.12.0...v1.12.1) (2025-02-10)


### Bug Fixes

* Handle api_key prefix in auth header ([#495](https://github.com/launchdarkly/ldcli/issues/495)) ([216a951](https://github.com/launchdarkly/ldcli/commit/216a9516d207ba9bf724449e67d4ecac3a732417))

## [1.12.0](https://github.com/launchdarkly/ldcli/compare/v1.11.0...v1.12.0) (2025-02-06)


### Features

* Implement backup and restore of dev-server database ([#488](https://github.com/launchdarkly/ldcli/issues/488)) ([f0dd661](https://github.com/launchdarkly/ldcli/commit/f0dd66184e20242bbffff57e9978eab5f01e3203))
* Implement backup and restore of dev-server database ([#488](https://github.com/launchdarkly/ldcli/issues/488)) ([f0dd661](https://github.com/launchdarkly/ldcli/commit/f0dd66184e20242bbffff57e9978eab5f01e3203))
* Skip syncing on start if flag set ([#485](https://github.com/launchdarkly/ldcli/issues/485)) ([d85b862](https://github.com/launchdarkly/ldcli/commit/d85b86243a128ef0d7dd954e73424eb04a7619b9))


### Bug Fixes

* Correct sync once description ([#487](https://github.com/launchdarkly/ldcli/issues/487)) ([fa2abf3](https://github.com/launchdarkly/ldcli/commit/fa2abf38ee73c34f8a6cfc5af289eb2ce3348d1b))

## [1.11.0](https://github.com/launchdarkly/ldcli/compare/v1.10.1...v1.11.0) (2025-01-31)


### Features

* add new resources & commands from updated openapi spec ([#478](https://github.com/launchdarkly/ldcli/issues/478)) ([b3f690c](https://github.com/launchdarkly/ldcli/commit/b3f690cc8ebfcadf97fef93f0b4cb184960a4b2b))
* Added support for AI Configs ([#475](https://github.com/launchdarkly/ldcli/issues/475)) ([30a99df](https://github.com/launchdarkly/ldcli/commit/30a99dff565d6300d2aa3d5f16f9632ab1c1f2c8))

## [1.10.1](https://github.com/launchdarkly/ldcli/compare/v1.10.0...v1.10.1) (2025-01-29)


### Bug Fixes

* Add empty segments to streaming response ([#473](https://github.com/launchdarkly/ldcli/issues/473)) ([9f0f407](https://github.com/launchdarkly/ldcli/commit/9f0f4073edcdb49f18a774b923519325f225c672))

## [1.10.0](https://github.com/launchdarkly/ldcli/compare/v1.9.1...v1.10.0) (2025-01-27)


### Features

* **dev-server:** Support polling API ([#466](https://github.com/launchdarkly/ldcli/issues/466)) ([8917573](https://github.com/launchdarkly/ldcli/commit/89175734102307592ca7055f8393d33ce30fcd41))

## [1.9.1](https://github.com/launchdarkly/ldcli/compare/v1.9.0...v1.9.1) (2025-01-02)


### Bug Fixes

* Adjust payload format for PHP endpoints ([#467](https://github.com/launchdarkly/ldcli/issues/467)) ([80d8be2](https://github.com/launchdarkly/ldcli/commit/80d8be2238544305646d6425e011ec1ab6c88493))

## [1.9.0](https://github.com/launchdarkly/ldcli/compare/v1.8.1...v1.9.0) (2024-12-09)


### Features

* Add options to sync environment at dev-server startup ([#463](https://github.com/launchdarkly/ldcli/issues/463)) ([a9f61c5](https://github.com/launchdarkly/ldcli/commit/a9f61c5d4051c2664e57e19f9d4a82d682f78a3c))

## [1.8.1](https://github.com/launchdarkly/ldcli/compare/v1.8.0...v1.8.1) (2024-10-29)


### Bug Fixes

* Trigger change events when overrides are deleted ([#455](https://github.com/launchdarkly/ldcli/issues/455)) ([6548beb](https://github.com/launchdarkly/ldcli/commit/6548beb2ddff67ffc55b5dae0373f1deb70cbafd))

## [1.8.0](https://github.com/launchdarkly/ldcli/compare/v1.7.4...v1.8.0) (2024-10-17)


### Features

* **dev-server:** Add toast for successful sync and warning for failure ([#450](https://github.com/launchdarkly/ldcli/issues/450)) ([2831519](https://github.com/launchdarkly/ldcli/commit/2831519f6ac4da7beaa415a5512a06ef5b961ab8))

## [1.7.4](https://github.com/launchdarkly/ldcli/compare/v1.7.3...v1.7.4) (2024-10-08)


### Bug Fixes

* First open of the environment selector it can sometimes show a diff environment as selected ([#448](https://github.com/launchdarkly/ldcli/issues/448)) ([fca0b66](https://github.com/launchdarkly/ldcli/commit/fca0b66b577a9843e7e94f5bf3a0ba29fdc72efb))

## [1.7.3](https://github.com/launchdarkly/ldcli/compare/v1.7.2...v1.7.3) (2024-10-07)


### Bug Fixes

* Retry when there are 429s on flag metadata fetches ([#446](https://github.com/launchdarkly/ldcli/issues/446)) ([e5da2e9](https://github.com/launchdarkly/ldcli/commit/e5da2e95b62ac34d47a3e686b275c7a64702612e))

## [1.7.2](https://github.com/launchdarkly/ldcli/compare/v1.7.1...v1.7.2) (2024-10-01)


### Bug Fixes

* LaunchDevly UI: Add testing framework ([#442](https://github.com/launchdarkly/ldcli/issues/442)) ([eac35d5](https://github.com/launchdarkly/ldcli/commit/eac35d5b7254f9910c8accc42d6fe15077246479))

## [1.7.1](https://github.com/launchdarkly/ldcli/compare/v1.7.0...v1.7.1) (2024-10-01)


### Bug Fixes

* Context updating, environment rate limiting, toggle styling ([#437](https://github.com/launchdarkly/ldcli/issues/437)) ([c7832d5](https://github.com/launchdarkly/ldcli/commit/c7832d5061f93caff2cb1ed23fdc2fb393e08c13))

## [1.7.0](https://github.com/launchdarkly/ldcli/compare/v1.6.0...v1.7.0) (2024-09-16)


### Features

* Add command to launchDevly to update the project environment and context ([#433](https://github.com/launchdarkly/ldcli/issues/433)) ([1415e4a](https://github.com/launchdarkly/ldcli/commit/1415e4a7c8061a8745981cc3a7781bf56d420a8a))
* Remove the sync endpoint in favor of patch project endpoint ([#431](https://github.com/launchdarkly/ldcli/issues/431)) ([d3622a0](https://github.com/launchdarkly/ldcli/commit/d3622a07f7b502be6eca35686bdbd1a9f863695a))

## [1.6.0](https://github.com/launchdarkly/ldcli/compare/v1.5.0...v1.6.0) (2024-09-13)


### Features

* Implement environment update functionality in launchdevly ui ([#423](https://github.com/launchdarkly/ldcli/issues/423)) ([216dc95](https://github.com/launchdarkly/ldcli/commit/216dc95aa93d4866e5ada2eb69749d8eb5644956))


### Bug Fixes

* LaunchDevly: Cleanup code and remove only show overrides when there are no overrides ([#427](https://github.com/launchdarkly/ldcli/issues/427)) ([860b657](https://github.com/launchdarkly/ldcli/commit/860b6579baf488cf692a892e5d82e8c664c29f4a))
* LaunchDevly: Pagination for 'Only show flags with overrides' ([#426](https://github.com/launchdarkly/ldcli/issues/426)) ([28bfb60](https://github.com/launchdarkly/ldcli/commit/28bfb60cbd5a29f1dd9aea5a36c5e2759e7546af))
* LaunchDevly: Search clear not clearing filter ([#424](https://github.com/launchdarkly/ldcli/issues/424)) ([dd9df47](https://github.com/launchdarkly/ldcli/commit/dd9df474413f068b7579288f155a9dc51d9baf0e))

## [1.5.0](https://github.com/launchdarkly/ldcli/compare/v1.4.4...v1.5.0) (2024-09-06)


### Features

* Pick from list of real variations ([#420](https://github.com/launchdarkly/ldcli/issues/420)) ([91e8cbf](https://github.com/launchdarkly/ldcli/commit/91e8cbf8ba82cdff1625914a0e8b7fad5605da39))


### Bug Fixes

* Add dev server to usage template ([#411](https://github.com/launchdarkly/ldcli/issues/411)) ([66a6a25](https://github.com/launchdarkly/ldcli/commit/66a6a25fb20b8c4bafd8730b4d45b97882adb8c3))
* dev server commands emit events ([#410](https://github.com/launchdarkly/ldcli/issues/410)) ([2019b77](https://github.com/launchdarkly/ldcli/commit/2019b772cab8fd585bed6b58e3625fc873e1fa84))
* Handle unhandled errors in dev server UI ([#416](https://github.com/launchdarkly/ldcli/issues/416)) ([afe5281](https://github.com/launchdarkly/ldcli/commit/afe5281868e26839f36eb91b4b3c7254aa98f7dc))
* Propagate dev server errors in CLI compatible format ([#412](https://github.com/launchdarkly/ldcli/issues/412)) ([67cc93a](https://github.com/launchdarkly/ldcli/commit/67cc93a6b3129956b228fe1d1506d277abc3b0b1))

## [1.4.4](https://github.com/launchdarkly/ldcli/compare/v1.4.3...v1.4.4) (2024-08-19)


### Bug Fixes

* Use musl libs for static binary ([#407](https://github.com/launchdarkly/ldcli/issues/407)) ([d30fed0](https://github.com/launchdarkly/ldcli/commit/d30fed020e067c5be891dbe9653e9342082ffbcb))


### Reverts

* Use ubuntu for the base image ([#408](https://github.com/launchdarkly/ldcli/issues/408)) ([a164ca7](https://github.com/launchdarkly/ldcli/commit/a164ca774615020ff5667c36b8cb6c8143117162))

## [1.4.3](https://github.com/launchdarkly/ldcli/compare/v1.4.2...v1.4.3) (2024-08-16)


### Bug Fixes

* rebuild UI to incorporate sync button ([#403](https://github.com/launchdarkly/ldcli/issues/403)) ([c28b34d](https://github.com/launchdarkly/ldcli/commit/c28b34db3012e18836967006c8d4cf0d0fd3da59))

## [1.4.2](https://github.com/launchdarkly/ldcli/compare/v1.4.1...v1.4.2) (2024-08-16)


### Bug Fixes

* Use ubuntu for the base image ([#401](https://github.com/launchdarkly/ldcli/issues/401)) ([92aec6e](https://github.com/launchdarkly/ldcli/commit/92aec6ecfce63f7d16b22a0c71a8e030f3f31be7))

## [1.4.1](https://github.com/launchdarkly/ldcli/compare/v1.4.0...v1.4.1) (2024-08-16)


### Bug Fixes

* Attach the docker socket to the build container ([#399](https://github.com/launchdarkly/ldcli/issues/399)) ([03e9697](https://github.com/launchdarkly/ldcli/commit/03e96972363e5020186b9c9d295eea83f5cb3908))

## [1.4.0](https://github.com/launchdarkly/ldcli/compare/v1.3.0...v1.4.0) (2024-08-14)


### Features

* Add project selector and sync button to LaunchDevly UI ([#392](https://github.com/launchdarkly/ldcli/issues/392)) ([aa0e1e3](https://github.com/launchdarkly/ldcli/commit/aa0e1e36beaa1c700f5f82dfb26e658cb87db879))

## [1.3.0](https://github.com/launchdarkly/ldcli/compare/v1.2.0...v1.3.0) (2024-08-14)


### Features

* Add dev server (AKA LaunchDevly) ([#364](https://github.com/launchdarkly/ldcli/issues/364)) ([373bb0a](https://github.com/launchdarkly/ldcli/commit/373bb0acd80009c8d5e90909ceed55d3c5f4ddb7))
* use SDK metadata ([#378](https://github.com/launchdarkly/ldcli/issues/378)) ([b0e03ca](https://github.com/launchdarkly/ldcli/commit/b0e03cad4daa7614e747e4f7c83999f33cda3ed8))


### Bug Fixes

* Remove stutter from "fetching {sdk name} SDK SDK" ([#391](https://github.com/launchdarkly/ldcli/issues/391)) ([82bd8de](https://github.com/launchdarkly/ldcli/commit/82bd8debe1d7f93e4531eafb4a6d28c370699bd5))

## [1.2.0](https://github.com/launchdarkly/ldcli/compare/v1.1.1...v1.2.0) (2024-07-15)


### Features

* Can fetch a token based on the device code ([#323](https://github.com/launchdarkly/ldcli/issues/323)) ([769b925](https://github.com/launchdarkly/ldcli/commit/769b925dc25ba52eedaa426b46de4a1a3843d281))
* Create login command ([#319](https://github.com/launchdarkly/ldcli/issues/319)) ([f151a71](https://github.com/launchdarkly/ldcli/commit/f151a71d4981bfefd9913179b156c7f1f0139a20))
* Open browser automatically during login command ([#351](https://github.com/launchdarkly/ldcli/issues/351)) ([846c5c3](https://github.com/launchdarkly/ldcli/commit/846c5c339c57be48ffb179ef7da1c77e7c880e1c))
* sc-240964/fetch token ([#326](https://github.com/launchdarkly/ldcli/issues/326)) ([58dc226](https://github.com/launchdarkly/ldcli/commit/58dc2268fa153247b0dcc2649de560ea67938423))
* sc-240965/check current access token ([#324](https://github.com/launchdarkly/ldcli/issues/324)) ([edb3d2d](https://github.com/launchdarkly/ldcli/commit/edb3d2d54397d46bdff5607bccc75a3b84b09599))


### Bug Fixes

* Create config file if it does not exist ([#379](https://github.com/launchdarkly/ldcli/issues/379)) ([3e672ab](https://github.com/launchdarkly/ldcli/commit/3e672ab7bbeb2f19f04869bba3cf2ee2b65f0b6f))
* **deps:** use consistent Go version in builds and CI ([#377](https://github.com/launchdarkly/ldcli/issues/377)) ([83cf380](https://github.com/launchdarkly/ldcli/commit/83cf380596881f77ab0fe35f3d8305973475f3e2))
* Update readme about where config file is stored ([#325](https://github.com/launchdarkly/ldcli/issues/325)) ([82c94e9](https://github.com/launchdarkly/ldcli/commit/82c94e9ba1ac67cb04611d34f724c417e6995bbd))

## [1.1.1](https://github.com/launchdarkly/ldcli/compare/v1.1.0...v1.1.1) (2024-06-04)


### Bug Fixes

* Build windows binary ([#314](https://github.com/launchdarkly/ldcli/issues/314)) ([282550e](https://github.com/launchdarkly/ldcli/commit/282550e5bd28d314d32e18fc73de184935266fe9))

## [1.1.0](https://github.com/launchdarkly/ldcli/compare/v1.0.1...v1.1.0) (2024-05-31)


### Features

* add beta endpoints tor resource commands ([#307](https://github.com/launchdarkly/ldcli/issues/307)) ([03d71e3](https://github.com/launchdarkly/ldcli/commit/03d71e3ad5242e1d96e8e3d0941c1396ca54ebe4))
* Filter SDKs with / ([#306](https://github.com/launchdarkly/ldcli/issues/306)) ([29cf3b3](https://github.com/launchdarkly/ldcli/commit/29cf3b327f7b97bfa758772b947759208e2d5c6a))
* validate access token ([#308](https://github.com/launchdarkly/ldcli/issues/308)) ([5591a0a](https://github.com/launchdarkly/ldcli/commit/5591a0a9be9e463ce5e1355c61d1d4a847e5cfcf))


### Bug Fixes

* client request in config service ([#310](https://github.com/launchdarkly/ldcli/issues/310)) ([bc15520](https://github.com/launchdarkly/ldcli/commit/bc15520bba559aaa060537c2af751aee23cf863d))
* Fix linux build with CGO_ENABLED=0 ([#311](https://github.com/launchdarkly/ldcli/issues/311)) ([6de74ca](https://github.com/launchdarkly/ldcli/commit/6de74caaa84e11296b4b344de00c7ea4cc1c9826))
* Pass in markdown renderer to speed up command ([#313](https://github.com/launchdarkly/ldcli/issues/313)) ([699a980](https://github.com/launchdarkly/ldcli/commit/699a980fde8801acf4056aa50105939840d1d797))

## [1.0.1](https://github.com/launchdarkly/ldcli/compare/v1.0.0...v1.0.1) (2024-05-21)


### Bug Fixes

* add required annotation to data flags ([#302](https://github.com/launchdarkly/ldcli/issues/302)) ([72a3a92](https://github.com/launchdarkly/ldcli/commit/72a3a9239960f124a3b3f66cff5237b2dfc3e4fd))
* update Go module path to github.com/launchdarkly/ldcli ([#303](https://github.com/launchdarkly/ldcli/issues/303)) ([7c7925d](https://github.com/launchdarkly/ldcli/commit/7c7925ddde04b6ba5bc2e74e4ede9df71c822e40))

## [1.0.0](https://github.com/launchdarkly/ldcli/compare/v0.13.0...v1.0.0) (2024-05-16)


### ⚠ BREAKING CHANGES

* manual update of openapi docs and generated cmds

### Features

* add archive flag cmd ([#287](https://github.com/launchdarkly/ldcli/issues/287)) ([1c6f55b](https://github.com/launchdarkly/ldcli/commit/1c6f55b7081bf115497ece015427f1349050d2b6))
* config feedback ([#292](https://github.com/launchdarkly/ldcli/issues/292)) ([0268ab6](https://github.com/launchdarkly/ldcli/commit/0268ab63eb5bc9fcc8234837b6b18c35ee8d9f6c))
* manual update of openapi docs and generated cmds ([65d5caf](https://github.com/launchdarkly/ldcli/commit/65d5caf652ce27d60e22202e5d7fecf8f3449b66))
* support default resources in config ([#286](https://github.com/launchdarkly/ldcli/issues/286)) ([afa9142](https://github.com/launchdarkly/ldcli/commit/afa9142fc53aaab56860bf493455f6acd3e68559))


### Bug Fixes

* completion cmd usage & short description ([#281](https://github.com/launchdarkly/ldcli/issues/281)) ([362b23c](https://github.com/launchdarkly/ldcli/commit/362b23cf5f543c28c75d9cd157a8b0f35009b94f))

## [0.13.0](https://github.com/launchdarkly/ldcli/compare/v0.12.1...v0.13.0) (2024-05-14)


### Features

* track setup completed ([#272](https://github.com/launchdarkly/ldcli/issues/272)) ([6554b7d](https://github.com/launchdarkly/ldcli/commit/6554b7d5ca29c59ca089b755b8a925d7065cfca7))


### Bug Fixes

* add back member invite alias ([#276](https://github.com/launchdarkly/ldcli/issues/276)) ([a5d0a8c](https://github.com/launchdarkly/ldcli/commit/a5d0a8c032d57d1e685edc52ad22feafa41ff6b3))
* Fix typo in README ([#278](https://github.com/launchdarkly/ldcli/issues/278)) ([6404aa0](https://github.com/launchdarkly/ldcli/commit/6404aa05b5bd875e5116b880d1629536a6489bde))
* fix viewport ([#280](https://github.com/launchdarkly/ldcli/issues/280)) ([d079561](https://github.com/launchdarkly/ldcli/commit/d079561f63b284da9025611eb74a06c36cc41e8e))
* remove bad template func ([#275](https://github.com/launchdarkly/ldcli/issues/275)) ([5de0112](https://github.com/launchdarkly/ldcli/commit/5de0112cb21d0662c9c58a0bc41ea41623f6a7eb))
* toggle flag aliases ([#269](https://github.com/launchdarkly/ldcli/issues/269)) ([76de2a5](https://github.com/launchdarkly/ldcli/commit/76de2a5f85e84dcaf2e64e27820c85205aebf650))
* update usage template to only show flags when present ([#273](https://github.com/launchdarkly/ldcli/issues/273)) ([68e6b5c](https://github.com/launchdarkly/ldcli/commit/68e6b5ce6684075b07ae7958f375eeed3ce29780))

## [0.12.1](https://github.com/launchdarkly/ldcli/compare/v0.12.0...v0.12.1) (2024-05-10)


### Miscellaneous Chores

* release 0.12.1 ([#265](https://github.com/launchdarkly/ldcli/issues/265)) ([33f606d](https://github.com/launchdarkly/ldcli/commit/33f606d394fd67b5a353d669ead3dfad98de68fc))

## [0.12.0](https://github.com/launchdarkly/ldcli/compare/v0.11.0...v0.12.0) (2024-05-10)


### Features

* break out required and optional flags in subcommand help ([#262](https://github.com/launchdarkly/ldcli/issues/262)) ([f3075bf](https://github.com/launchdarkly/ldcli/commit/f3075bf2d5144b67bbafd2afeb1fbad69f193124))
* hide resources ([#254](https://github.com/launchdarkly/ldcli/issues/254)) ([af22b5d](https://github.com/launchdarkly/ldcli/commit/af22b5d501c08d48bb466a99b39c868c6f2a2679))
* show pagination ([#261](https://github.com/launchdarkly/ldcli/issues/261)) ([9a71cfe](https://github.com/launchdarkly/ldcli/commit/9a71cfe6fededaa2fe2e89970fe69ba91a86c055))


### Bug Fixes

* fix go sdk instructions ([#253](https://github.com/launchdarkly/ldcli/issues/253)) ([2fe1c8a](https://github.com/launchdarkly/ldcli/commit/2fe1c8a4bd283fe3bd703ad80fc4fff36687b5f4))
* Fix plaintext output for a resource with only and ID ([#263](https://github.com/launchdarkly/ldcli/issues/263)) ([e9139c0](https://github.com/launchdarkly/ldcli/commit/e9139c0df2a9e166a0ec2977b2559627e645775f))
* remove http client timeout for resources ([#259](https://github.com/launchdarkly/ldcli/issues/259)) ([56cbcdb](https://github.com/launchdarkly/ldcli/commit/56cbcdb54daa1e2823db64c7c03418fdc9a36994))
* typo in SDK setup steps ([#257](https://github.com/launchdarkly/ldcli/issues/257)) ([99379aa](https://github.com/launchdarkly/ldcli/commit/99379aae617f66d1678b4f465b8088aaec0fffd1))

## [0.11.0](https://github.com/launchdarkly/ldcli/compare/v0.10.0...v0.11.0) (2024-05-07)


### Features

* create and generate template from template data for teams ([#238](https://github.com/launchdarkly/ldcli/issues/238)) ([bf2f0a1](https://github.com/launchdarkly/ldcli/commit/bf2f0a10aeba241ef32bf7c37b8a58ce1f2567d4))
* generate remaining resources commands from openapi spec ([#244](https://github.com/launchdarkly/ldcli/issues/244)) ([e78e32b](https://github.com/launchdarkly/ldcli/commit/e78e32b5f53b13ac17a2575c479f00cdebc590b4))
* throttle flag toggle ([#243](https://github.com/launchdarkly/ldcli/issues/243)) ([3b88329](https://github.com/launchdarkly/ldcli/commit/3b88329d3e2dc4a57f8b70cef9078b40a1103b00))
* track help cmd ([#245](https://github.com/launchdarkly/ldcli/issues/245)) ([1ebc398](https://github.com/launchdarkly/ldcli/commit/1ebc398a184239a62df7b1ac5e33f123f342c6c1))


### Bug Fixes

* remove old members cmd ([#249](https://github.com/launchdarkly/ldcli/issues/249)) ([27c72ce](https://github.com/launchdarkly/ldcli/commit/27c72ce35c4369ea1a19166b9ed96a99f8543913))

## [0.10.0](https://github.com/launchdarkly/ldcli/compare/v0.9.0...v0.10.0) (2024-05-02)


### Features

* generate teams operation data from openapi spec ([#226](https://github.com/launchdarkly/ldcli/issues/226)) ([e96fb54](https://github.com/launchdarkly/ldcli/commit/e96fb54fef91a08df3e6b3d3cf690fcf15c0dd94))
* generic api request function ([#218](https://github.com/launchdarkly/ldcli/issues/218)) ([0141d07](https://github.com/launchdarkly/ldcli/commit/0141d07c02bfdf60b8ee5bad2f5981348180242d))
* update sdk instructions ([#230](https://github.com/launchdarkly/ldcli/issues/230)) ([2909424](https://github.com/launchdarkly/ldcli/commit/29094241577240f7899391807cd8ab5bd2e531b2))

## [0.9.0](https://github.com/launchdarkly/ldcli/compare/v0.8.1...v0.9.0) (2024-04-30)


### Features

* Add additional help text with missing access-token ([#219](https://github.com/launchdarkly/ldcli/issues/219)) ([b74053c](https://github.com/launchdarkly/ldcli/commit/b74053cbda60f8450b6c943d7f55bc3cc8eb649e))
* add hardcoded operation command with no body ([#211](https://github.com/launchdarkly/ldcli/issues/211)) ([c27e904](https://github.com/launchdarkly/ldcli/commit/c27e90431aaecd5e2c76fd47009c5b59e2d246d0))
* Add valid config fields to its help ([#217](https://github.com/launchdarkly/ldcli/issues/217)) ([ffa9fb3](https://github.com/launchdarkly/ldcli/commit/ffa9fb32274ddc54d9086d0c79a4f518660a83a6))
* added cmd completed to commands ([#200](https://github.com/launchdarkly/ldcli/issues/200)) ([bf0f6aa](https://github.com/launchdarkly/ldcli/commit/bf0f6aa51ee92acae053a6ee53b5fb49693dc782))
* allow users to opt out of analytics tracking ([#206](https://github.com/launchdarkly/ldcli/issues/206)) ([e782a43](https://github.com/launchdarkly/ldcli/commit/e782a431eb7cc73da863c8736c2fed6a82c26d7c))
* Create an --output/-o flag for JSON or plain text responses ([#195](https://github.com/launchdarkly/ldcli/issues/195)) ([96474cd](https://github.com/launchdarkly/ldcli/commit/96474cdaaba4175d1b0d9c20c4d1ece8b43ef7ee))
* hardcoded resource cmds ([#203](https://github.com/launchdarkly/ldcli/issues/203)) ([b8dc52a](https://github.com/launchdarkly/ldcli/commit/b8dc52a0fbde1c6f7c67ea102ca2893031ac0de3))
* output flag all commands ([#201](https://github.com/launchdarkly/ldcli/issues/201)) ([1670cae](https://github.com/launchdarkly/ldcli/commit/1670cae8239555920587af7fb619e564b93af0fe))
* output in config ([#209](https://github.com/launchdarkly/ldcli/issues/209)) ([e246cbc](https://github.com/launchdarkly/ldcli/commit/e246cbc692634334bee7d77403daca142f4afc8f))
* plaintext success response ([#210](https://github.com/launchdarkly/ldcli/issues/210)) ([82244ed](https://github.com/launchdarkly/ldcli/commit/82244edd2983da668480b9f6f0f6784c25e48938))
* show successful resource delete message ([#212](https://github.com/launchdarkly/ldcli/issues/212)) ([c1c3c1a](https://github.com/launchdarkly/ldcli/commit/c1c3c1a2f74216db7f1c2e8cdc78123d5c9ffc49))
* track cli command run events ([#189](https://github.com/launchdarkly/ldcli/issues/189)) ([fd98b42](https://github.com/launchdarkly/ldcli/commit/fd98b421cf09c7ee50266d9d73a654101ad11d7d))
* track cli setup step started event ([#215](https://github.com/launchdarkly/ldcli/issues/215)) ([25b9f2e](https://github.com/launchdarkly/ldcli/commit/25b9f2e6c7577ff300cc09f493ed16dfb4be6917))
* track sdk selected on setup ([#221](https://github.com/launchdarkly/ldcli/issues/221)) ([2e3445c](https://github.com/launchdarkly/ldcli/commit/2e3445c7487babb65b8b50a27cd05f866510de76))
* track setup flag toggle event ([#222](https://github.com/launchdarkly/ldcli/issues/222)) ([3b408cc](https://github.com/launchdarkly/ldcli/commit/3b408cca643f5a2a70dc320305a30b5d13a0df77))


### Bug Fixes

* config action output ([#225](https://github.com/launchdarkly/ldcli/issues/225)) ([889d8a2](https://github.com/launchdarkly/ldcli/commit/889d8a268c8c3fa6ec20857f4f7745c447deb7eb))
* Fix data flag JSON error handling ([#214](https://github.com/launchdarkly/ldcli/issues/214)) ([a469c0c](https://github.com/launchdarkly/ldcli/commit/a469c0c8b7d7854feda27c40a3bfcacf1b1b2986))
* remove get projects limit ([68d0bf0](https://github.com/launchdarkly/ldcli/commit/68d0bf04607133293d87108cf67e9354c0394c96))

## [0.8.1](https://github.com/launchdarkly/ldcli/compare/v0.8.0...v0.8.1) (2024-04-22)


### Bug Fixes

* Don't find/replace FLAG_KEY in SDK instructions ([#193](https://github.com/launchdarkly/ldcli/issues/193)) ([39ea1ce](https://github.com/launchdarkly/ldcli/commit/39ea1ce37e25619ad7059a6dccd54837fdb6c7b3))

## [0.8.0](https://github.com/launchdarkly/ldcli/compare/v0.7.0...v0.8.0) (2024-04-18)


### Features

* add get subcommand to flag ([#180](https://github.com/launchdarkly/ldcli/issues/180)) ([19443ab](https://github.com/launchdarkly/ldcli/commit/19443ab96420cd93af277ece0a9f069d11bbd375))
* display current flag state on toggle flag page ([#183](https://github.com/launchdarkly/ldcli/issues/183)) ([cfb3c1f](https://github.com/launchdarkly/ldcli/commit/cfb3c1fb206e7838ef4237167e242e8785a8a08e))


### Bug Fixes

* Change config file location ([#185](https://github.com/launchdarkly/ldcli/issues/185)) ([cc987c4](https://github.com/launchdarkly/ldcli/commit/cc987c46c4550a0fba2800470fd0961901ba1a61))
* remove gif and reference from readme ([#184](https://github.com/launchdarkly/ldcli/issues/184)) ([db6f378](https://github.com/launchdarkly/ldcli/commit/db6f378fc7bf1db6a1b7dc5979ec9064ac4030b8))
* Show help when running `ldcli config` ([#186](https://github.com/launchdarkly/ldcli/issues/186)) ([92a3e51](https://github.com/launchdarkly/ldcli/commit/92a3e51d96d25e02162f79235f0a82a0db67da98))

## [0.7.0](https://github.com/launchdarkly/ldcli/compare/v0.6.0...v0.7.0) (2024-04-16)


### Features

* Add config command ([#175](https://github.com/launchdarkly/ldcli/issues/175)) ([c1feb53](https://github.com/launchdarkly/ldcli/commit/c1feb53e3499af5b8c9d57cd49f76d97205b4429))
* add remaining SDK instructions ([#164](https://github.com/launchdarkly/ldcli/issues/164)) ([284669d](https://github.com/launchdarkly/ldcli/commit/284669d181e825fa5d0918cdac13ca0bb12ca9ff))
* change flag toggle success message for mobile sdks ([#156](https://github.com/launchdarkly/ldcli/issues/156)) ([37c2d6d](https://github.com/launchdarkly/ldcli/commit/37c2d6d9c96fb207d56deca4d7906fe5c89b5f6a))
* publish to npm ([#159](https://github.com/launchdarkly/ldcli/issues/159)) ([461467f](https://github.com/launchdarkly/ldcli/commit/461467f1b0b94037d15e2553a9a08983272ca9ea))
* support env vars ([#171](https://github.com/launchdarkly/ldcli/issues/171)) ([b0380ca](https://github.com/launchdarkly/ldcli/commit/b0380caafa35579a55420ef29f8e31fb7fcd9105))
* Use new sdk instructions instead of hello READMEs ([#152](https://github.com/launchdarkly/ldcli/issues/152)) ([6826a5c](https://github.com/launchdarkly/ldcli/commit/6826a5c9b61705f1e8f340bbd22779330cd8ee34))


### Bug Fixes

* embed instructions files & show error during show sdk step ([#174](https://github.com/launchdarkly/ldcli/issues/174)) ([ae07b46](https://github.com/launchdarkly/ldcli/commit/ae07b461f93e1f3c797138d0b89cdb7a6d16f297))
* remove mouse wheel support from show sdk & show scroll options in help view ([#161](https://github.com/launchdarkly/ldcli/issues/161)) ([99015b1](https://github.com/launchdarkly/ldcli/commit/99015b113077a881eb5886e86b5de8b9b82af4d2))
* remove side borders from show SDK viewport ([#162](https://github.com/launchdarkly/ldcli/issues/162)) ([d111c61](https://github.com/launchdarkly/ldcli/commit/d111c61c1f6792e2d1e88f45646a0828ec72dca6))
* space above pagination dots and pagination bug ([#155](https://github.com/launchdarkly/ldcli/issues/155)) ([adbc53c](https://github.com/launchdarkly/ldcli/commit/adbc53c0ee39e0f9de6c54e7e8e4111f8665e6aa))

## [0.6.0](https://github.com/launchdarkly/ldcli/compare/v0.5.0...v0.6.0) (2024-04-09)


### Features

* make sdk instructions scrollable ([#150](https://github.com/launchdarkly/ldcli/issues/150)) ([8055927](https://github.com/launchdarkly/ldcli/commit/805592776b336b3eb8bf0e99247025ee170d1b30))
* show success message after creating a flag ([#134](https://github.com/launchdarkly/ldcli/issues/134)) ([f817856](https://github.com/launchdarkly/ldcli/commit/f817856158d8205fbd11952ac2a664137900566c))

## [0.5.0](https://github.com/launchdarkly/ldcli/compare/v0.4.0...v0.5.0) (2024-04-05)


### Features

* show help text ([#138](https://github.com/launchdarkly/ldcli/issues/138)) ([69d7f5e](https://github.com/launchdarkly/ldcli/commit/69d7f5ee03579fc6c3cb34fb00fb6f07ba90bf84))

## [0.4.0](https://github.com/launchdarkly/ldcli/compare/v0.3.0...v0.4.0) (2024-04-05)


### Features

* publish docker image ([#99](https://github.com/launchdarkly/ldcli/issues/99)) ([a294ce0](https://github.com/launchdarkly/ldcli/commit/a294ce063e608a6dbee5ff8a2fb32f329d643083))


### Bug Fixes

* create flag prompt should be on the same line as text ([#135](https://github.com/launchdarkly/ldcli/issues/135)) ([52aa92b](https://github.com/launchdarkly/ldcli/commit/52aa92b647710f86f531b69afb3be50baf452a8d))

## [0.3.0](https://github.com/launchdarkly/ldcli/compare/v0.2.0...v0.3.0) (2024-04-04)


### Features

* Can go back to choose SDK page from show SDK instructions ([#120](https://github.com/launchdarkly/ldcli/issues/120)) ([6900bc6](https://github.com/launchdarkly/ldcli/commit/6900bc6301bf668830ca029867f6d9de4c555d85))


### Bug Fixes

* add instructions to continue from show sdk step ([#117](https://github.com/launchdarkly/ldcli/issues/117)) ([4baf2d0](https://github.com/launchdarkly/ldcli/commit/4baf2d0b2850b3979267f1d2ab964b5a295a27e3))
* fix the step count ([#121](https://github.com/launchdarkly/ldcli/issues/121)) ([1943c45](https://github.com/launchdarkly/ldcli/commit/1943c4590587f0a3b84e60c6a1628a2ed37254b6))
* remove id from goreleaser homebrew build config ([#125](https://github.com/launchdarkly/ldcli/issues/125)) ([56538cd](https://github.com/launchdarkly/ldcli/commit/56538cd34bb3ea908e4622a110ab6f486c288b86))

## [0.2.0](https://github.com/launchdarkly/ldcli/compare/v0.1.0...v0.2.0) (2024-04-03)


### Features

* add ldcli formula to homebrew-tap ([#108](https://github.com/launchdarkly/ldcli/issues/108)) ([1d638dc](https://github.com/launchdarkly/ldcli/commit/1d638dc0bf23f1e9fab96718a0a0058a74284dc0))
* Add more help in error message ([#72](https://github.com/launchdarkly/ldcli/issues/72)) ([6221983](https://github.com/launchdarkly/ldcli/commit/62219838f1c815695f6529252ded80170f267dcf))
* add sdk instructions step to quickstart ([#91](https://github.com/launchdarkly/ldcli/issues/91)) ([bf4aba6](https://github.com/launchdarkly/ldcli/commit/bf4aba61651c7bc359157e39abceb9b4bf7b101e))
* add toggle flag step ([#111](https://github.com/launchdarkly/ldcli/issues/111)) ([9cd4018](https://github.com/launchdarkly/ldcli/commit/9cd401883f0b2a9b1d84fde095658316091ecd3d))
* add toggle on and off aliases to update flag ([#82](https://github.com/launchdarkly/ldcli/issues/82)) ([7b6c6f1](https://github.com/launchdarkly/ldcli/commit/7b6c6f1e160598353ab0ed0e93cbc1bd3dd04360))
* alias command to invite members ([#84](https://github.com/launchdarkly/ldcli/issues/84)) ([7002866](https://github.com/launchdarkly/ldcli/commit/7002866263f510637546c3fea02608083cfb689b))
* better flag create error handling ([#85](https://github.com/launchdarkly/ldcli/issues/85)) ([708925b](https://github.com/launchdarkly/ldcli/commit/708925b4978f85539fffca513c84434f00b5d08f))
* Create choose SDK view ([#89](https://github.com/launchdarkly/ldcli/issues/89)) ([7518423](https://github.com/launchdarkly/ldcli/commit/7518423da3712fa2986fe20935428d7336d21b81))
* create command to get an environment ([#96](https://github.com/launchdarkly/ldcli/issues/96)) ([19b4ede](https://github.com/launchdarkly/ldcli/commit/19b4ede40d836855896c06105e7f0fb01d7e6161))
* create command to invite members ([#68](https://github.com/launchdarkly/ldcli/issues/68)) ([e1a2ca5](https://github.com/launchdarkly/ldcli/commit/e1a2ca5d09415143cc0673674d83d29fc1a99e17))
* create prod-ready quickstart command ([#75](https://github.com/launchdarkly/ldcli/issues/75)) ([7768bfa](https://github.com/launchdarkly/ldcli/commit/7768bfae10842292e615c5da8b18e3ee94066049))
* pass in optional role flag when using members invite ([#90](https://github.com/launchdarkly/ldcli/issues/90)) ([b51470d](https://github.com/launchdarkly/ldcli/commit/b51470d54d6c63fcc478b64770a2c6e91a2539fb))
* setting version dynamically ([#83](https://github.com/launchdarkly/ldcli/issues/83)) ([7e4e794](https://github.com/launchdarkly/ldcli/commit/7e4e7943a425689e342e34c55a613bf02b7c44c2))
* Show error along with message and quit if applicable ([#87](https://github.com/launchdarkly/ldcli/issues/87)) ([f076a59](https://github.com/launchdarkly/ldcli/commit/f076a59772b85b095411f63f35e1c66bee0304d0))


### Bug Fixes

* fix err messages for toggle flag command ([#112](https://github.com/launchdarkly/ldcli/issues/112)) ([9b385e9](https://github.com/launchdarkly/ldcli/commit/9b385e9a0816ba1677aaf170b1186f86f69d786a))
* members create cmd should invite multiple members ([#103](https://github.com/launchdarkly/ldcli/issues/103)) ([c575248](https://github.com/launchdarkly/ldcli/commit/c575248c6ab058622dd6e55f2b312656743e4cff))
* rebind projKey flag to update subcommand ([#62](https://github.com/launchdarkly/ldcli/issues/62)) ([1f0f898](https://github.com/launchdarkly/ldcli/commit/1f0f898511716becdf57ecd90a81ee84c56b1217))
* remove create flag placeholder text ([#114](https://github.com/launchdarkly/ldcli/issues/114)) ([3e8624d](https://github.com/launchdarkly/ldcli/commit/3e8624d6e70c45285143a5bbded5c917fff829bc))

## 0.1.0 (2024-03-22)

### Miscellaneous Chores

* release initial version
