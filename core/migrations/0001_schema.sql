-- Core schema, version 1: what the portal keeps for every app behind it.
--
-- Naming is Squirrel's and Packrat's: Title_Case tables and columns,
-- PK_/UN_/FK_/CK_/IX_/TR_ names. The identifiers are deliberately NOT
-- double-quoted, so PostgreSQL folds them to lower case in the catalogue:
-- `SELECT Name FROM Users` and `select name from users` are the same query,
-- and psql's \d shows the lower-case names.
--
-- Nothing here names its schema: the file is applied with the schema first
-- in the search path (Core for the portal, a throwaway one in tests), and
-- everything lands there.
--
-- Column types: *_UTC columns are `timestamp(0)` holding UTC wall time.


-- ---------------------------------------------------------------------------
-- Helper functions
-- ---------------------------------------------------------------------------

-- Current UTC wall time as timestamp(0) (the T-SQL GETUTCDATE()).
CREATE FUNCTION UTC_Now() RETURNS timestamp(0)
    LANGUAGE sql STABLE
    RETURN (now() AT TIME ZONE 'UTC')::timestamp(0);


-- ---------------------------------------------------------------------------
-- Users: the people who log in, and the owners that are not people
-- ---------------------------------------------------------------------------
-- One row per user of every app. A virtual user is an owner that is not a
-- person (a couple's "Joint", a business): apps can point at it like at any
-- other user, but it cannot log in and so has neither a password nor the
-- admin flag. Everyone who can log in can use every app; an admin can also
-- manage the users, the API tokens and the updates.
--
-- Password_Hash is an argon2id hash in the usual
-- "$argon2id$v=19$m=...,t=...,p=...$salt$hash" form; null = no password yet
-- (the user is asked to choose one the first time they log in).
CREATE TABLE Users (
    ID            smallserial  NOT NULL,
    Name          varchar(127) NOT NULL,
    Color         char(7),                           -- "#rrggbb"; null = an automatic colour
    Is_Virtual    bool         NOT NULL DEFAULT false,
    Is_Admin      bool         NOT NULL DEFAULT false,
    Password_Hash varchar(255),
    CONSTRAINT PK_Users PRIMARY KEY (ID),
    CONSTRAINT UN_Users UNIQUE (Name),
    CONSTRAINT CK_Users_Color CHECK (Color ~ '^#[0-9a-f]{6}$'),
    CONSTRAINT CK_Users_Virtual CHECK (NOT (Is_Virtual AND (Password_Hash IS NOT NULL OR Is_Admin)))
);


-- ---------------------------------------------------------------------------
-- User_Sessions: logged-in browsers
-- ---------------------------------------------------------------------------
-- The SHA-256 of the random token in the browser's cookie (the token itself
-- is never stored). A session lasts until it has gone unused for the portal's
-- idle limit (Last_Seen_UTC), or until logout.
CREATE TABLE User_Sessions (
    Token_Hash    bytea        NOT NULL,
    User_ID       smallint     NOT NULL,
    Created_UTC   timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Last_Seen_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    CONSTRAINT PK_User_Sessions PRIMARY KEY (Token_Hash),
    CONSTRAINT FK_User_Sessions_User_ID FOREIGN KEY (User_ID) REFERENCES Users (ID) ON DELETE CASCADE
);
CREATE INDEX IX_User_Sessions_User_ID ON User_Sessions (User_ID);

-- Making a user virtual takes away their password and admin flag and logs
-- them out everywhere.
CREATE FUNCTION TR_Users_Virtual() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.Is_Virtual THEN
        NEW.Password_Hash := NULL;
        NEW.Is_Admin := false;
        IF TG_OP = 'UPDATE' THEN
            DELETE FROM User_Sessions WHERE User_ID = NEW.ID;
        END IF;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER TR_Users_Virtual
    BEFORE INSERT OR UPDATE ON Users
    FOR EACH ROW EXECUTE FUNCTION TR_Users_Virtual();

-- The function finds User_Sessions beside it whatever the caller's search
-- path is (an administrator in psql updating core.users, say).
DO $$
BEGIN
    EXECUTE format('ALTER FUNCTION %I.TR_Users_Virtual() SET search_path = %I', current_schema(), current_schema());
END $$;


-- ---------------------------------------------------------------------------
-- API_Tokens: what other programs present instead of a session
-- ---------------------------------------------------------------------------
-- A token is issued for one app and is good on the paths that app says take
-- one (its integration API). Like a session's, only the SHA-256 of the token
-- is kept; the token itself is shown once, when it is made. Name says what
-- uses it ("magpie") and is what the app is told about the caller.
CREATE TABLE API_Tokens (
    ID            serial       NOT NULL,
    App           varchar(31)  NOT NULL,
    Name          varchar(63)  NOT NULL,
    Token_Hash    bytea        NOT NULL,
    Created_UTC   timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Last_Used_UTC timestamp(0),
    CONSTRAINT PK_API_Tokens PRIMARY KEY (ID),
    CONSTRAINT UN_API_Tokens UNIQUE (App, Name),
    CONSTRAINT UN_API_Tokens_Token_Hash UNIQUE (Token_Hash),
    CONSTRAINT CK_API_Tokens_App CHECK (App ~ '^[a-z][a-z0-9-]{0,30}$'),
    CONSTRAINT CK_API_Tokens_Name CHECK (Name <> '')
);


-- ---------------------------------------------------------------------------
-- What the apps may see
-- ---------------------------------------------------------------------------
-- Every app's database role is a member of burrow_apps (the install scripts
-- see to it). Apps read the users and point foreign keys at them; they see
-- neither password hashes nor sessions nor tokens, and cannot change a user.
-- A scratch or test database has no such role, and nothing to grant.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'burrow_apps') THEN
        EXECUTE format('GRANT USAGE ON SCHEMA %I TO burrow_apps', current_schema());
        EXECUTE format('GRANT SELECT (ID, Name, Color, Is_Virtual, Is_Admin), REFERENCES (ID) ON %I.Users TO burrow_apps', current_schema());
    END IF;
END $$;
