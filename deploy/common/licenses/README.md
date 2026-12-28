# License texts the apps ship

The full texts of third-party licenses that the desktop apps' packages
carry and that no source tree or archive the build unpacks provides. They
never change for the versions pinned, so they are kept here and copied by
deploy/common/license_texts.sh, each checked against the SHA-256 its build
script pins. They are upstream text, kept byte for byte as they came.
Fetching them at each build stopped builds twice: www.gnu.org did not answer
GitHub's Windows runners (10 December 2026), and raw.githubusercontent.com
answered 503 for minutes (28 December 2026).

| File | From | Pinned in |
| --- | --- | --- |
| apache-2.0.txt | https://www.apache.org/licenses/LICENSE-2.0.txt (the same bytes as tessdata_fast's LICENSE at tag 4.1.0) | APACHE2_SHA256, deploy/windows/build_app.sh; TESSDATA_LICENSE_SHA256, deploy/common/pins.sh |
| lgpl-2.1.txt | https://www.gnu.org/licenses/old-licenses/lgpl-2.1.txt | LGPL21_SHA256, deploy/windows/build_app.sh |
| lgpl-3.0.txt | https://www.gnu.org/licenses/lgpl-3.0.txt | LGPL3_SHA256, deploy/windows/build_app.sh |
| gcc-COPYING3.txt | COPYING3 in https://github.com/gcc-mirror/gcc at tag releases/gcc-11.5.0 | GCC_COPYING3_SHA256, deploy/common/pins.sh |
| gcc-COPYING.RUNTIME.txt | COPYING.RUNTIME in https://github.com/gcc-mirror/gcc at tag releases/gcc-11.5.0 | GCC_RUNTIME_EXCEPTION_SHA256, deploy/common/pins.sh |
| GUFI-LICENSE.txt | LICENSE.txt in https://github.com/mar-file-system/GUFI at commit f2292ea596405c245fec8d4306cc5b14e736d61f (GUFI_COMMIT) | GUFI_LICENSE_SHA256, deploy/windows/build_app.sh and deploy/mac/build_app.sh |

A new pin of GCC's license tag or of GUFI_COMMIT needs the new text here
with its new SHA-256.
