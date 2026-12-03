-- The code of a device sign-in of Codex. Stage 2, part 6, rules 50 to 58, sprint B.
-- The machine reports the vendor's address and the one-time code in SignInCode, and the watch shows
-- them while the attempt waits for the owner. Both go when the attempt ends. Neither is a secret of
-- the sign-in: the session that the device sign-in produces goes to OpenBao only.
ALTER TABLE sign_in_attempts
    ADD COLUMN verification_url text CHECK (octet_length(verification_url) BETWEEN 9 AND 512 AND verification_url LIKE 'https://%'),
    ADD COLUMN user_code text CHECK (user_code ~ '^[A-Za-z0-9-]{1,32}$'),
    ADD CHECK ((verification_url IS NULL) = (user_code IS NULL)),
    ADD CHECK (method = 'device_code' OR verification_url IS NULL),
    ADD CHECK (ended_at IS NULL OR verification_url IS NULL);
