# Backend storage

Cartographer persists state in one bbolt file. Metadata is stored in a `meta` bucket, and application records are stored in namespace buckets under `data_store`.

```text
cartographer.bbolt
├── meta
└── data_store
    ├── default
    ├── production
    └── <namespace>
```

Each namespace key stores a JSON-encoded record. The backend interface is consumed by server operations for add, delete, get, namespace listing, and full-value reads. See `pkg/types/backend/` and `pkg/backends/boltdb/` when changing persistence behavior.
