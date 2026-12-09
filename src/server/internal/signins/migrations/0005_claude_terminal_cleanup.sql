-- Output is held only in the service's in-memory cache. Replacing the server
-- clears that cache before serving requests. Remove legacy Claude terminal
-- attempts once so queued reports cannot refill it after startup. Do not touch
-- stored credentials or the attempts of the other harnesses.
-- The startup migration transaction has a five-minute deadline.
DELETE FROM sign_in_attempts
WHERE method = 'terminal'
  AND sign_in_id IN (SELECT id FROM sign_ins WHERE harness = 'claude');
