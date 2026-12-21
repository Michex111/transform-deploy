---
title: Storage
description: S3-compatible blob stores with access keys and tokens.
order: 6
---

A blob store holds files. It speaks S3, so any S3 tool works, and it has an SDK for your app.

## Create a store

Open **Storage**, create a store, give it a name and a region, and choose private or public access. Private is the default. Switching to public asks you to confirm.

## Keys

A store has two kinds of credentials, on its **Keys** page.

| Credential | Use it for |
|---|---|
| **S3 access key** | Any S3 client. The Access Key ID is public. The Secret Access Key is shown once, when you create it |
| **Token** | The SDK and the REST API. Read-write or read-only, with an optional expiry |

Copy the secret before you close the dialog. It cannot be shown again; create a new key if it is lost. Revoke a key or token from its menu.

## Connect a project

On the store's **Projects** page, connect a project and choose the environments and the token kind. Transform writes the variables for you:

```bash
BLOB_STORE_ID=...
BLOB_READ_WRITE_TOKEN=...   # or BLOB_READ_ONLY_TOKEN
```

Use the **.env.local** button on the store to copy them for local work.

## SDK

```bash
npm install @transform/blob
```

## Use an S3 client

The endpoint, bucket and region are on the Keys page. Use path-style addressing.

```js
import { S3Client } from "@aws-sdk/client-s3";

const s3 = new S3Client({
  region: "your-region",
  endpoint: "https://your-store-endpoint",
  forcePathStyle: true,
  credentials: { accessKeyId: process.env.S3_ACCESS_KEY_ID, secretAccessKey: process.env.S3_SECRET_ACCESS_KEY },
});
```

## Limits

Hobby has 1 store, Pro 5 and Scale 25. Viewers can see a store but never its secrets.
