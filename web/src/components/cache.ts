import type { CartographerData } from '../shared/types.js';

// Cache configuration
const CACHE_TTL_MS = 480 * 60 * 1000; // 8 hours default TTL
const CACHE_STORAGE_KEY = 'cartographer_cache';
const CACHE_ENABLED_STORAGE_KEY = 'cartographer_note_cache_enabled';

export interface CacheEntry<T> {
    data: T;
    timestamp: number;
    ttl: number;
}

// Cache keyed by query path to handle different query parameters
// Use in-memory Map for fast access, but persist to localStorage
const mainDataCache: Map<string, CacheEntry<CartographerData>> = new Map();
// Until the server confirms anonymous reads are allowed, never use the query cache.
let privateReads = true;

export function setPrivateReadMode(required: boolean): void {
    if (required) invalidateCache();
    privateReads = required;
    if (!required) loadCacheFromStorage();
}

// Load cache from localStorage on initialization
function loadCacheFromStorage(): void {
    if (!isNoteCacheEnabled()) {
        invalidateCache();
        return;
    }

    try {
        const stored = localStorage.getItem(CACHE_STORAGE_KEY);
        if (stored) {
            const cacheData = JSON.parse(stored);
            Object.entries(cacheData).forEach(([key, value]) => {
                mainDataCache.set(key, value as CacheEntry<CartographerData>);
            });
        }
    } catch (err) {
        console.error('Error loading cache from localStorage:', err);
    }
}

// Save cache to localStorage
function saveCacheToStorage(): void {
    try {
        const cacheData: Record<string, CacheEntry<CartographerData>> = {};
        mainDataCache.forEach((value, key) => {
            cacheData[key] = value;
        });
        localStorage.setItem(CACHE_STORAGE_KEY, JSON.stringify(cacheData));
    } catch (err) {
        console.error('Error saving cache to localStorage:', err);
    }
}

// The authentication gate initializes the cache only for public-read instances.

export function isCacheValid<T>(cache: CacheEntry<T> | null | undefined): boolean {
    if (!cache) {
        console.log('Cache entry not found');
        return false;
    }
    const now = Date.now();
    return (now - cache.timestamp) < cache.ttl;
}

// isNoteCacheEnabled returns whether this browser should reuse stored note queries.
export function isNoteCacheEnabled(): boolean {
    return localStorage.getItem(CACHE_ENABLED_STORAGE_KEY) !== 'false';
}

// setNoteCacheEnabled persists the browser preference and clears notes when disabled.
export function setNoteCacheEnabled(enabled: boolean): void {
    localStorage.setItem(CACHE_ENABLED_STORAGE_KEY, String(enabled));
    if (!enabled) {
        invalidateCache();
    }
}

// getCacheEntry returns a stored note query when note caching is enabled.
export function getCacheEntry(queryPath: string): CacheEntry<CartographerData> | undefined {
    if (privateReads || !isNoteCacheEnabled()) {
        return undefined;
    }

    let cachedEntry = mainDataCache.get(queryPath);
    
    // Fallback: check localStorage if not in memory cache
    if (!cachedEntry) {
        try {
            const stored = localStorage.getItem(CACHE_STORAGE_KEY);
            if (stored) {
                const cacheData = JSON.parse(stored);
                if (cacheData[queryPath]) {
                    cachedEntry = cacheData[queryPath] as CacheEntry<CartographerData>;
                    // Restore to memory cache
                    mainDataCache.set(queryPath, cachedEntry);
                }
            }
        } catch (err) {
            console.error('Error reading from localStorage:', err);
        }
    }
    
    return cachedEntry;
}

// setCacheEntry stores a note query when note caching is enabled.
export function setCacheEntry(queryPath: string, data: CartographerData): void {
    if (privateReads || !isNoteCacheEnabled()) {
        return;
    }

    const cacheEntry: CacheEntry<CartographerData> = {
        data: data,
        timestamp: Date.now(),
        ttl: CACHE_TTL_MS
    };
    mainDataCache.set(queryPath, cacheEntry);
    saveCacheToStorage(); // Persist to localStorage
}

// getCacheSize returns the number of note queries held in memory.
export function getCacheSize(): number {
    return mainDataCache.size;
}

// getCacheKeys returns the query paths currently held in the note cache.
export function getCacheKeys(): string[] {
    return Array.from(mainDataCache.keys());
}

// invalidateCache clears note queries from memory and persistent browser storage.
export function invalidateCache(): void {
    mainDataCache.clear();
    localStorage.removeItem(CACHE_STORAGE_KEY);
}
