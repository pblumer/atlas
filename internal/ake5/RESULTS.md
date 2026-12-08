
### Estate of 1000 nodes (seed 42)

1021 nodes, 2845 edges (76 asserted: 20 policies, 1 sources). Generate 4ms; index build (CSR, stats, name postings) 1ms, heap 0.1 MB.

| Use case | Principal | p50 / p99 (incl. authorization) | authorization share | mean / max visits | mean batches | mean objects decided | mean result | mean stops |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| U1 impact of a worker | Ops (95 %) | 9.7µs / 57.7µs | 50 % | 48.5 / 281 | 4.6 | 46.2 | 42.9 | 2.3 |
| U1 impact of a worker | Bob (35 %) | 4.4µs / 21.5µs | 55 % | 22.2 / 96 | 3.8 | 22.9 | 8.8 | 13.1 |
| U2 what a capability depends on | Ops (95 %) | 2.7µs / 6.7µs | 51 % | 11.9 / 34 | 3.3 | 12.3 | 10.9 | 0.5 |
| U2 what a capability depends on | Bob (35 %) | 1.8µs / 6µs | 45 % | 6.3 / 14 | 3.1 | 7.2 | 2.3 | 4.0 |
| U3 what a policy governs (verified only) | Ops (95 %) | 1.6µs / 4.5µs | 42 % | 7.3 / 21 | 2.9 | 6.4 | 5.2 | 0.2 |
| U3 what a policy governs (verified only) | Bob (35 %) | 800ns / 2.7µs | 38 % | 5.5 / 13 | 2.3 | 4.5 | 2.1 | 1.5 |
| U4 policies governing a process, as of a past time | Ops (95 %) | 600ns / 2µs | 38 % | 1.2 / 6 | 1.7 | 2.1 | 0.1 | 0.1 |
| U4 policies governing a process, as of a past time | Bob (35 %) | 600ns / 1.2µs | 37 % | 1.2 / 5 | 1.7 | 2.1 | 0.0 | 0.7 |

Refusal on the estimate, over all 16000 walks above (estimate vs actual visits):

| Budget | Estimator | queries over budget | refused correctly | refused falsely | missed (cap would end it) |
| --- | --- | --- | --- | --- | --- |
| 25 | authorized first hop | 1971 (12.32 %) | 1971 (12.32 %) | 5646 (35.29 %) | 0 (0.00 %) |
| 25 | raw first hop (AKE2) | 1971 (12.32 %) | 1971 (12.32 %) | 8477 (52.98 %) | 0 (0.00 %) |
| 100 | authorized first hop | 225 (1.41 %) | 225 (1.41 %) | 2096 (13.10 %) | 0 (0.00 %) |
| 100 | raw first hop (AKE2) | 225 (1.41 %) | 225 (1.41 %) | 2602 (16.26 %) | 0 (0.00 %) |
| 1000 | authorized first hop | 0 (0.00 %) | 0 (0.00 %) | 58 (0.36 %) | 0 (0.00 %) |
| 1000 | raw first hop (AKE2) | 0 (0.00 %) | 0 (0.00 %) | 152 (0.95 %) | 0 (0.00 %) |

The 20 most-used workers as U1 starts (Ops):

| Visit cap | p50 / max latency | mean / max visits | partial answers |
| --- | --- | --- | --- |
| none | 18µs / 52.5µs | 111 / 281 | 0 of 20 |
| 1000 | 19.3µs / 47.7µs | 111 / 281 | 0 of 20 |
| 100 | 16.1µs / 19.2µs | 84 / 100 | 9 of 20 |

U1 (Ops) with part of the edges in the delta instead of the CSR:

| Delta share | p50 / p99 |
| --- | --- |
| 0 % | 3.9µs / 34µs |
| 1 % | 7.4µs / 50.4µs |
| 10 % | 6.1µs / 49.1µs |

Search by name-token prefix (3 letters), top 20 visible:

| Principal | p50 / p99 | mean objects decided | mean hits |
| --- | --- | --- | --- |
| Ops | 3.2µs / 4.4µs | 64 | 20.0 |
| Bob | 3.7µs / 7.3µs | 65 | 20.0 |

Audit digest of a U1 query (SHA-256 over its canonical JSON): 890ns each.

### Estate of 10000 nodes (seed 42)

10210 nodes, 28596 edges (699 asserted: 200 policies, 10 sources). Generate 37ms; index build (CSR, stats, name postings) 9ms, heap 0.4 MB.

| Use case | Principal | p50 / p99 (incl. authorization) | authorization share | mean / max visits | mean batches | mean objects decided | mean result | mean stops |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| U1 impact of a worker | Ops (95 %) | 9.8µs / 73.5µs | 54 % | 49.0 / 457 | 4.6 | 48.5 | 45.1 | 2.4 |
| U1 impact of a worker | Bob (35 %) | 4.8µs / 27.5µs | 55 % | 23.5 / 206 | 3.7 | 24.2 | 8.3 | 14.9 |
| U2 what a capability depends on | Ops (95 %) | 1.6µs / 6.8µs | 53 % | 13.1 / 44 | 3.4 | 14.0 | 12.3 | 0.7 |
| U2 what a capability depends on | Bob (35 %) | 1µs / 3.2µs | 51 % | 6.4 / 29 | 3.1 | 7.4 | 2.4 | 4.0 |
| U3 what a policy governs (verified only) | Ops (95 %) | 800ns / 3µs | 43 % | 6.4 / 23 | 2.7 | 5.9 | 4.7 | 0.1 |
| U3 what a policy governs (verified only) | Bob (35 %) | 400ns / 3.6µs | 32 % | 3.6 / 10 | 2.0 | 2.9 | 1.0 | 0.9 |
| U4 policies governing a process, as of a past time | Ops (95 %) | 400ns / 1.3µs | 38 % | 1.2 / 9 | 1.7 | 2.0 | 0.1 | 0.1 |
| U4 policies governing a process, as of a past time | Bob (35 %) | 400ns / 1.1µs | 39 % | 1.1 / 6 | 1.7 | 2.0 | 0.0 | 0.7 |

Refusal on the estimate, over all 16000 walks above (estimate vs actual visits):

| Budget | Estimator | queries over budget | refused correctly | refused falsely | missed (cap would end it) |
| --- | --- | --- | --- | --- | --- |
| 25 | authorized first hop | 1991 (12.44 %) | 1991 (12.44 %) | 5757 (35.98 %) | 0 (0.00 %) |
| 25 | raw first hop (AKE2) | 1991 (12.44 %) | 1991 (12.44 %) | 7888 (49.30 %) | 0 (0.00 %) |
| 100 | authorized first hop | 286 (1.79 %) | 286 (1.79 %) | 2205 (13.78 %) | 0 (0.00 %) |
| 100 | raw first hop (AKE2) | 286 (1.79 %) | 286 (1.79 %) | 2826 (17.66 %) | 0 (0.00 %) |
| 1000 | authorized first hop | 0 (0.00 %) | 0 (0.00 %) | 78 (0.49 %) | 0 (0.00 %) |
| 1000 | raw first hop (AKE2) | 0 (0.00 %) | 0 (0.00 %) | 164 (1.02 %) | 0 (0.00 %) |

The 20 most-used workers as U1 starts (Ops):

| Visit cap | p50 / max latency | mean / max visits | partial answers |
| --- | --- | --- | --- |
| none | 22.2µs / 51.2µs | 227 / 457 | 0 of 20 |
| 1000 | 24.6µs / 43.9µs | 227 / 457 | 0 of 20 |
| 100 | 9.1µs / 9.5µs | 95 / 100 | 19 of 20 |

U1 (Ops) with part of the edges in the delta instead of the CSR:

| Delta share | p50 / p99 |
| --- | --- |
| 0 % | 4.4µs / 35.8µs |
| 1 % | 8.1µs / 58.6µs |
| 10 % | 5.4µs / 41.2µs |

Search by name-token prefix (3 letters), top 20 visible:

| Principal | p50 / p99 | mean objects decided | mean hits |
| --- | --- | --- | --- |
| Ops | 3.9µs / 5.3µs | 64 | 20.0 |
| Bob | 3.8µs / 8.9µs | 73 | 20.0 |

Audit digest of a U1 query (SHA-256 over its canonical JSON): 930ns each.

### Estate of 100000 nodes (seed 42)

102100 nodes, 286180 edges (6933 asserted: 2000 policies, 100 sources). Generate 260ms; index build (CSR, stats, name postings) 47ms, heap 3.9 MB.

| Use case | Principal | p50 / p99 (incl. authorization) | authorization share | mean / max visits | mean batches | mean objects decided | mean result | mean stops |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| U1 impact of a worker | Ops (95 %) | 8.2µs / 54.3µs | 54 % | 47.7 / 424 | 4.5 | 47.6 | 44.2 | 2.4 |
| U1 impact of a worker | Bob (35 %) | 3.8µs / 24.4µs | 55 % | 23.4 / 236 | 3.7 | 24.2 | 8.2 | 15.1 |
| U2 what a capability depends on | Ops (95 %) | 2.2µs / 9.9µs | 50 % | 13.2 / 43 | 3.4 | 14.2 | 12.5 | 0.7 |
| U2 what a capability depends on | Bob (35 %) | 1.5µs / 5µs | 49 % | 6.3 / 23 | 3.1 | 7.3 | 2.2 | 4.1 |
| U3 what a policy governs (verified only) | Ops (95 %) | 1.4µs / 5.8µs | 44 % | 6.8 / 23 | 2.9 | 6.3 | 5.2 | 0.1 |
| U3 what a policy governs (verified only) | Bob (35 %) | 500ns / 2.6µs | 43 % | 3.7 / 15 | 2.2 | 3.2 | 1.1 | 1.1 |
| U4 policies governing a process, as of a past time | Ops (95 %) | 700ns / 1.6µs | 37 % | 1.2 / 9 | 1.7 | 2.1 | 0.1 | 0.1 |
| U4 policies governing a process, as of a past time | Bob (35 %) | 700ns / 1.6µs | 39 % | 1.1 / 7 | 1.7 | 2.0 | 0.0 | 0.7 |

Refusal on the estimate, over all 16000 walks above (estimate vs actual visits):

| Budget | Estimator | queries over budget | refused correctly | refused falsely | missed (cap would end it) |
| --- | --- | --- | --- | --- | --- |
| 25 | authorized first hop | 1984 (12.40 %) | 1984 (12.40 %) | 5707 (35.67 %) | 0 (0.00 %) |
| 25 | raw first hop (AKE2) | 1984 (12.40 %) | 1984 (12.40 %) | 7719 (48.24 %) | 0 (0.00 %) |
| 100 | authorized first hop | 276 (1.73 %) | 276 (1.73 %) | 2216 (13.85 %) | 0 (0.00 %) |
| 100 | raw first hop (AKE2) | 276 (1.73 %) | 276 (1.73 %) | 2813 (17.58 %) | 0 (0.00 %) |
| 1000 | authorized first hop | 0 (0.00 %) | 0 (0.00 %) | 69 (0.43 %) | 0 (0.00 %) |
| 1000 | raw first hop (AKE2) | 0 (0.00 %) | 0 (0.00 %) | 173 (1.08 %) | 0 (0.00 %) |

The 20 most-used workers as U1 starts (Ops):

| Visit cap | p50 / max latency | mean / max visits | partial answers |
| --- | --- | --- | --- |
| none | 119µs / 186.1µs | 316 / 524 | 0 of 20 |
| 1000 | 72.7µs / 147.4µs | 316 / 524 | 0 of 20 |
| 100 | 11.3µs / 18.4µs | 90 / 100 | 18 of 20 |

U1 (Ops) with part of the edges in the delta instead of the CSR:

| Delta share | p50 / p99 |
| --- | --- |
| 0 % | 8µs / 56µs |
| 1 % | 8.2µs / 55.6µs |
| 10 % | 8.2µs / 52.1µs |

Search by name-token prefix (3 letters), top 20 visible:

| Principal | p50 / p99 | mean objects decided | mean hits |
| --- | --- | --- | --- |
| Ops | 3.5µs / 6.6µs | 64 | 20.0 |
| Bob | 4µs / 10.2µs | 73 | 20.0 |

Audit digest of a U1 query (SHA-256 over its canonical JSON): 1.03µs each.

### Estate of 1000000 nodes (seed 42)

1021000 nodes, 2859679 edges (69850 asserted: 20000 policies, 1000 sources). Generate 3.269s; index build (CSR, stats, name postings) 574ms, heap 37.7 MB.

| Use case | Principal | p50 / p99 (incl. authorization) | authorization share | mean / max visits | mean batches | mean objects decided | mean result | mean stops |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| U1 impact of a worker | Ops (95 %) | 18.9µs / 117.9µs | 61 % | 50.2 / 353 | 4.6 | 50.0 | 46.6 | 2.4 |
| U1 impact of a worker | Bob (35 %) | 8.1µs / 52.8µs | 63 % | 22.0 / 163 | 3.6 | 22.9 | 7.7 | 14.2 |
| U2 what a capability depends on | Ops (95 %) | 5.1µs / 20.9µs | 58 % | 13.0 / 43 | 3.4 | 14.0 | 12.4 | 0.7 |
| U2 what a capability depends on | Bob (35 %) | 3.6µs / 11.4µs | 57 % | 6.2 / 24 | 3.1 | 7.2 | 2.1 | 4.0 |
| U3 what a policy governs (verified only) | Ops (95 %) | 3.3µs / 11.7µs | 49 % | 6.7 / 28 | 2.9 | 6.3 | 5.1 | 0.1 |
| U3 what a policy governs (verified only) | Bob (35 %) | 1.1µs / 6.4µs | 50 % | 3.7 / 18 | 2.2 | 3.3 | 1.1 | 1.2 |
| U4 policies governing a process, as of a past time | Ops (95 %) | 1.7µs / 6.6µs | 43 % | 1.2 / 9 | 1.7 | 2.0 | 0.1 | 0.1 |
| U4 policies governing a process, as of a past time | Bob (35 %) | 1.7µs / 5.5µs | 44 % | 1.1 / 7 | 1.7 | 2.1 | 0.0 | 0.7 |

Refusal on the estimate, over all 16000 walks above (estimate vs actual visits):

| Budget | Estimator | queries over budget | refused correctly | refused falsely | missed (cap would end it) |
| --- | --- | --- | --- | --- | --- |
| 25 | authorized first hop | 1978 (12.36 %) | 1978 (12.36 %) | 5743 (35.89 %) | 0 (0.00 %) |
| 25 | raw first hop (AKE2) | 1978 (12.36 %) | 1978 (12.36 %) | 7769 (48.56 %) | 0 (0.00 %) |
| 100 | authorized first hop | 321 (2.01 %) | 321 (2.01 %) | 2166 (13.54 %) | 0 (0.00 %) |
| 100 | raw first hop (AKE2) | 321 (2.01 %) | 321 (2.01 %) | 2768 (17.30 %) | 0 (0.00 %) |
| 1000 | authorized first hop | 0 (0.00 %) | 0 (0.00 %) | 75 (0.47 %) | 0 (0.00 %) |
| 1000 | raw first hop (AKE2) | 0 (0.00 %) | 0 (0.00 %) | 163 (1.02 %) | 0 (0.00 %) |

The 20 most-used workers as U1 starts (Ops):

| Visit cap | p50 / max latency | mean / max visits | partial answers |
| --- | --- | --- | --- |
| none | 226.2µs / 402µs | 408 / 615 | 0 of 20 |
| 1000 | 160.3µs / 249.5µs | 408 / 615 | 0 of 20 |
| 100 | 17.4µs / 23.3µs | 90 / 100 | 18 of 20 |

U1 (Ops) with part of the edges in the delta instead of the CSR:

| Delta share | p50 / p99 |
| --- | --- |
| 0 % | 18.5µs / 119.5µs |
| 1 % | 20.2µs / 128.5µs |
| 10 % | 20.1µs / 122.4µs |

Search by name-token prefix (3 letters), top 20 visible:

| Principal | p50 / p99 | mean objects decided | mean hits |
| --- | --- | --- | --- |
| Ops | 3.7µs / 7.7µs | 64 | 20.0 |
| Bob | 4.4µs / 14.5µs | 73 | 20.0 |

Audit digest of a U1 query (SHA-256 over its canonical JSON): 890ns each.
