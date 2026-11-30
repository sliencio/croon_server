ALTER TABLE listening ADD COLUMN client_type TEXT NOT NULL DEFAULT '';
ALTER TABLE music_history ADD COLUMN client_type TEXT NOT NULL DEFAULT '';
ALTER TABLE listening_activity ADD COLUMN client_type TEXT NOT NULL DEFAULT '';

UPDATE listening SET client_type = 'vscode', device_name = '' WHERE lower(trim(device_name)) = 'vs code';
UPDATE music_history SET client_type = 'vscode', device_name = '' WHERE lower(trim(device_name)) = 'vs code';
UPDATE listening_activity SET client_type = 'vscode', device_name = '' WHERE lower(trim(device_name)) = 'vs code';
