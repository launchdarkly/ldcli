// Postinstall step of the npm package. It downloads the ldcli binary so that the
// first run does not wait for it. A failure here does not fail the install,
// because the launcher tries the download again on the first run.
'use strict';

const { ensureBinary } = require('./ldcli.js');

ensureBinary().catch((err) => {
  process.stderr.write(`ldcli: postinstall did not download the binary: ${err.message}\n`);
  process.stderr.write('ldcli: the first run of ldcli will try again.\n');
});
