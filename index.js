'use strict';

const { run } = require('./deploy/pterodactyl.cjs');

run().then((code) => {
  process.exitCode = code;
}).catch((error) => {
  console.error(`[UmaGP] ${error.message}`);
  process.exitCode = 1;
});
