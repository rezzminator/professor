-- The country Cloudflare places each ping's request in: an ISO 3166-1 alpha-2
-- code, XX when Cloudflare cannot tell, T1 for Tor. Rows stored before this
-- migration hold NULL. The IP address itself is still never kept.
ALTER TABLE pings ADD COLUMN country TEXT;
