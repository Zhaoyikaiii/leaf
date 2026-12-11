CREATE VIRTUAL TABLE note_search USING fts5(
    path, title, content, content='notes', content_rowid='rowid', tokenize='trigram'
);
CREATE TRIGGER search_insert AFTER INSERT ON notes BEGIN
    INSERT INTO note_search(rowid,path,title,content) VALUES(new.rowid,new.path,new.title,new.content);
END;
CREATE TRIGGER search_delete AFTER DELETE ON notes BEGIN
    INSERT INTO note_search(note_search,rowid,path,title,content) VALUES('delete',old.rowid,old.path,old.title,old.content);
END;
CREATE TRIGGER search_update AFTER UPDATE OF path,title,content ON notes BEGIN
    INSERT INTO note_search(note_search,rowid,path,title,content) VALUES('delete',old.rowid,old.path,old.title,old.content);
    INSERT INTO note_search(rowid,path,title,content) VALUES(new.rowid,new.path,new.title,new.content);
END;
