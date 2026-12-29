# Third-party notices

adsctl is licensed under the MIT License ([LICENSE](LICENSE)). The repository contains no source code of others. A binary of adsctl contains the modules below, and the standard library of Go.

The list is the output of `go version -m` for the binaries of all platforms of a release. The licence and the copyright line of each module are read from the files of that version of the module. `TestNotices` of the package `e2e` fails when a module of the binary is not in the table, or has another version there.

| Module | Version | Licence | Copyright | Files in the module | In the binaries |
|---|---|---|---|---|---|
| `github.com/eclipse/paho.mqtt.golang` | v1.5.2 | EPL-2.0 OR BSD-3-Clause (Eclipse Distribution License 1.0) | Copyright (c) 2007, Eclipse Foundation, Inc. and its licensors | LICENSE, edl-v10, epl-v20, NOTICE.md | all |
| `github.com/gorilla/websocket` | v1.5.3 | BSD-2-Clause | Copyright (c) 2013 The Gorilla WebSocket Authors | LICENSE | all |
| `github.com/inconshreveable/mousetrap` | v1.1.0 | Apache-2.0 | Copyright 2022 Alan Shreve (@inconshreveable) | LICENSE | Windows only |
| `github.com/otfabric/go-ads` | v0.28.0 | MIT | Copyright (c) 2026 OT Fabric | LICENSE | all |
| `github.com/otfabric/go-ads/adsmqtt` | v0.1.0 | MIT | Copyright (c) 2026 OT Fabric | LICENSE | all |
| `github.com/otfabric/go-ads/adsserial` | v0.1.0 | MIT | Copyright (c) 2026 OT Fabric | LICENSE | all |
| `github.com/otfabric/go-serial` | v0.7.0 | MIT | Copyright (c) 2026 OT Fabric | LICENSE | all |
| `github.com/spf13/cobra` | v1.10.2 | Apache-2.0 | none in the file | LICENSE.txt | all |
| `github.com/spf13/pflag` | v1.0.9 | BSD-3-Clause | Copyright (c) 2012 Alex Ogier; Copyright (c) 2012 The Go Authors | LICENSE | all |
| `golang.org/x/net` | v0.65.0 | BSD-3-Clause | Copyright 2009 The Go Authors | LICENSE, PATENTS | all |
| `golang.org/x/sync` | v0.19.0 | BSD-3-Clause | Copyright 2009 The Go Authors | LICENSE, PATENTS | all |
| `golang.org/x/sys` | v0.51.0 | BSD-3-Clause | Copyright 2009 The Go Authors | LICENSE, PATENTS | all |
| `golang.org/x/term` | v0.49.0 | BSD-3-Clause | Copyright 2009 The Go Authors | LICENSE, PATENTS | all |
| Go standard library and runtime | the Go version of the release | BSD-3-Clause | Copyright 2009 The Go Authors | LICENSE, PATENTS | all |

- The source of a module is at `https://` and its path, and `https://pkg.go.dev/` and its path shows the files.
- go-ads has notices of its own for the recordings in its tests: [THIRD_PARTY_NOTICES.md of go-ads](https://github.com/otfabric/go-ads/blob/main/THIRD_PARTY_NOTICES.md). None of them is in a binary of adsctl.
- The files in [cmd/testdata/regedit](cmd/testdata/regedit/README.md) were made for this repository, with the registry editor of Windows. They are test data, and in no binary.

## Eclipse Paho

`github.com/eclipse/paho.mqtt.golang` is available under the Eclipse Public License 2.0 or the Eclipse Distribution License 1.0. adsctl uses it under the Eclipse Distribution License 1.0, which has the text of a BSD-3-Clause licence:

> Eclipse Distribution License - v 1.0
>
> Copyright (c) 2007, Eclipse Foundation, Inc. and its licensors.
>
> All rights reserved.
>
> Redistribution and use in source and binary forms, with or without modification, are permitted provided that the following conditions are met:
>
> Redistributions of source code must retain the above copyright notice, this list of conditions and the following disclaimer.
> Redistributions in binary form must reproduce the above copyright notice, this list of conditions and the following disclaimer in the documentation and/or other materials provided with the distribution.
> Neither the name of the Eclipse Foundation, Inc. nor the names of its contributors may be used to endorse or promote products derived from this software without specific prior written permission.
>
> THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

## gorilla/websocket

> Copyright (c) 2013 The Gorilla WebSocket Authors. All rights reserved.
>
> Redistribution and use in source and binary forms, with or without
> modification, are permitted provided that the following conditions are met:
>
> Redistributions of source code must retain the above copyright notice, this
> list of conditions and the following disclaimer.
>
> Redistributions in binary form must reproduce the above copyright notice,
> this list of conditions and the following disclaimer in the documentation
> and/or other materials provided with the distribution.
>
> THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
> ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
> WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
> DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
> FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
> DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
> SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
> CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
> OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
> OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

## spf13/pflag

> Copyright (c) 2012 Alex Ogier. All rights reserved.
> Copyright (c) 2012 The Go Authors. All rights reserved.
>
> Redistribution and use in source and binary forms, with or without
> modification, are permitted provided that the following conditions are
> met:
>
> * Redistributions of source code must retain the above copyright
> notice, this list of conditions and the following disclaimer.
> * Redistributions in binary form must reproduce the above
> copyright notice, this list of conditions and the following disclaimer
> in the documentation and/or other materials provided with the
> distribution.
> * Neither the name of Google Inc. nor the names of its
> contributors may be used to endorse or promote products derived from
> this software without specific prior written permission.
>
> THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
> "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
> LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
> A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
> OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
> SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
> LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
> DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
> THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
> (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
> OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

## golang.org/x/net, golang.org/x/sync, golang.org/x/sys, golang.org/x/term and the Go standard library

> Copyright 2009 The Go Authors.
>
> Redistribution and use in source and binary forms, with or without
> modification, are permitted provided that the following conditions are
> met:
>
> * Redistributions of source code must retain the above copyright
> notice, this list of conditions and the following disclaimer.
> * Redistributions in binary form must reproduce the above
> copyright notice, this list of conditions and the following disclaimer
> in the documentation and/or other materials provided with the
> distribution.
> * Neither the name of Google LLC nor the names of its
> contributors may be used to endorse or promote products derived from
> this software without specific prior written permission.
>
> THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
> "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
> LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
> A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
> OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
> SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
> LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
> DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
> THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
> (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
> OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

## spf13/cobra and inconshreveable/mousetrap

Both are under the Apache License, Version 2.0: <https://www.apache.org/licenses/LICENSE-2.0>. Neither has a NOTICE file. adsctl does not change their code.

## go-ads, adsmqtt, adsserial and go-serial

These are modules of OT Fabric under the MIT License, with the text of [LICENSE](LICENSE) of this repository.
