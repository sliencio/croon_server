-- Allow an explicit scrape to retry names that failed the old browsing lookup.
UPDATE music_artist_avatars SET retry_after = 0 WHERE path = '';
