-- Core schema, version 2: phones.
--
-- The Burrow app on a phone signs a user in once and then lets the suite's
-- other apps on that phone (Planner's, say) in as that user. The portal
-- keeps a row per signed-in phone and, under it, a token per app that phone
-- uses. Conventions as in 0001: nothing names its schema.


-- ---------------------------------------------------------------------------
-- Devices: signed-in phones
-- ---------------------------------------------------------------------------
-- What a browser's row in User_Sessions is, for a phone: the SHA-256 of the
-- random token the Burrow app holds (never the token), whose user it is, and
-- when it was last used. It lasts as a session does: until it has gone
-- unused for the portal's idle limit (Last_Seen_UTC; using one of its app
-- tokens counts), until it is signed out (on the phone, or from the Account
-- page), or until the user's password is changed or reset. Name is what the
-- phone calls itself ("Pixel 9"), for the Account page; two phones may share
-- one.
--
-- The device's own token is good for the portal's /api/device routes only:
-- it says who the phone is and mints the app tokens below. It opens no app.
CREATE TABLE Devices (
    ID            serial       NOT NULL,
    User_ID       smallint     NOT NULL,
    Name          varchar(63)  NOT NULL,
    Token_Hash    bytea        NOT NULL,
    Created_UTC   timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Last_Seen_UTC timestamp(0) NOT NULL DEFAULT UTC_Now(),
    CONSTRAINT PK_Devices PRIMARY KEY (ID),
    CONSTRAINT UN_Devices_Token_Hash UNIQUE (Token_Hash),
    CONSTRAINT FK_Devices_User_ID FOREIGN KEY (User_ID) REFERENCES Users (ID) ON DELETE CASCADE,
    CONSTRAINT CK_Devices_Name CHECK (Name <> '')
);
CREATE INDEX IX_Devices_User_ID ON Devices (User_ID);


-- ---------------------------------------------------------------------------
-- Device_App_Tokens: what a phone's apps present
-- ---------------------------------------------------------------------------
-- One token per device and app, minted by the device for the app on the
-- phone that asked for it. Presented as "Authorization: Bearer" on any path
-- of that app (and of no other), it is the device's user asking: the app
-- behind the portal is told what it is told for a logged-in browser. It
-- goes when its device does. Minting again replaces it.
CREATE TABLE Device_App_Tokens (
    Device_ID     int          NOT NULL,
    App           varchar(31)  NOT NULL,
    Token_Hash    bytea        NOT NULL,
    Created_UTC   timestamp(0) NOT NULL DEFAULT UTC_Now(),
    Last_Used_UTC timestamp(0),
    CONSTRAINT PK_Device_App_Tokens PRIMARY KEY (Device_ID, App),
    CONSTRAINT UN_Device_App_Tokens_Token_Hash UNIQUE (Token_Hash),
    CONSTRAINT FK_Device_App_Tokens_Device_ID FOREIGN KEY (Device_ID) REFERENCES Devices (ID) ON DELETE CASCADE,
    CONSTRAINT CK_Device_App_Tokens_App CHECK (App ~ '^[a-z][a-z0-9-]{0,30}$')
);


-- ---------------------------------------------------------------------------
-- A user made virtual is signed out of their phones too
-- ---------------------------------------------------------------------------
-- As 0001's, with the devices added. Replacing a function resets what was
-- set on it, so the search path is pinned again below.
CREATE OR REPLACE FUNCTION TR_Users_Virtual() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.Is_Virtual THEN
        NEW.Password_Hash := NULL;
        NEW.Is_Admin := false;
        IF TG_OP = 'UPDATE' THEN
            DELETE FROM User_Sessions WHERE User_ID = NEW.ID;
            DELETE FROM Devices WHERE User_ID = NEW.ID;
        END IF;
    END IF;
    RETURN NEW;
END $$;

DO $$
BEGIN
    EXECUTE format('ALTER FUNCTION %I.TR_Users_Virtual() SET search_path = %I', current_schema(), current_schema());
END $$;

-- (Nothing is granted to burrow_apps: like sessions and API tokens, these
-- tables are the portal's alone.)
