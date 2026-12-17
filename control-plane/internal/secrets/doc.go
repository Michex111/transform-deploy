// Package secrets encrypts and decrypts org secrets with envelope encryption.
//
// Every organization has a random data key (DEK). Values are sealed with the
// DEK (AES-256-GCM) and bound to where they belong: the organization, the
// service environment and the variable name, so a ciphertext copied to another
// row, variable or organization does not open. The DEK itself is stored
// wrapped by a key encryption key (KEK) that exists only in the control
// plane's configuration, never in the database. A ring of KEKs, each with an
// id, allows rotation: new keys are wrapped with the first, old ones keep
// opening until Vault.Rewrap has moved everything.
package secrets
