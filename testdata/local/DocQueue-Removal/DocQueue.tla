---- MODULE DocQueue ----
\* Model of apps/api/src/agency/document-queue.ts processDocument / abandonDocument
\* and the document removal route (routes.ts ~1700-1760). One document.
EXTENDS Naturals, FiniteSets
CONSTANTS Deliveries, MaxStoreFailures
None == "none"
VARIABLES status, mark, ended, text, pc, rpc, fails, dlq
vars == <<status, mark, ended, text, pc, rpc, fails, dlq>>

Init == /\ status = "processing" /\ mark = None /\ ended = {} /\ text = FALSE
        /\ pc = [d \in Deliveries |-> "find"] /\ rpc = "idle" /\ fails = 0 /\ dlq = "idle"

Go(d, l) == pc' = [pc EXCEPT ![d] = l]
CanFail == fails < MaxStoreFailures

\* processDocument: findDocument
Find(d) == pc[d] = "find" /\ (IF status = "processing" THEN Go(d, "start") ELSE Go(d, "done"))
           /\ UNCHANGED <<status, mark, ended, text, rpc, fails, dlq>>
\* startRead (startReading + take back a mark recorded as ended)
Start(d) == pc[d] = "start" /\ UNCHANGED <<status, ended, text, rpc, fails, dlq>>
   /\ (IF status # "processing" THEN Go(d, "done") /\ UNCHANGED mark
       ELSE IF mark = None \/ mark \in ended THEN mark' = d /\ Go(d, "end")
       ELSE Go(d, "done") /\ UNCHANGED mark)          \* deferral
\* endRead: store.endReading, else record in bucket
EndOk(d) == pc[d] = "end" /\ mark' = (IF mark = d THEN None ELSE mark) /\ Go(d, "put")
            /\ UNCHANGED <<status, ended, text, rpc, fails, dlq>>
EndFail(d) == pc[d] = "end" /\ CanFail /\ fails' = fails + 1 /\ ended' = ended \cup {d}
            /\ Go(d, "put") /\ UNCHANGED <<status, mark, text, rpc, dlq>>
\* storage.documents.put(keys.text)
Put(d) == pc[d] = "put" /\ text' = TRUE /\ Go(d, "finish")
          /\ UNCHANGED <<status, mark, ended, rpc, fails, dlq>>
\* finishProcessing
FinishOk(d) == pc[d] = "finish" /\ UNCHANGED <<mark, ended, text, rpc, fails, dlq>>
   /\ (IF status = "processing" THEN status' = "ready" /\ Go(d, "done")
       ELSE Go(d, "check") /\ UNCHANGED status)
FinishThrows(d) == pc[d] = "finish" /\ CanFail /\ fails' = fails + 1 /\ Go(d, "done")
   /\ UNCHANGED <<status, mark, ended, text, rpc, dlq>>
\* findDocument again; delete text when it has no characters
Check(d) == pc[d] = "check" /\ text' = (IF status = "ready" THEN text ELSE FALSE)
   /\ Go(d, "done") /\ UNCHANGED <<status, mark, ended, rpc, fails, dlq>>

\* abandonDocument (dead-letter queue), after every delivery is gone
Abandon == dlq = "idle" /\ \A d \in Deliveries : pc[d] = "done" /\ dlq' = "done"
   /\ (IF status = "processing" /\ (mark = None \/ mark \in ended)
       THEN status' = "failed" ELSE UNCHANGED status)
   /\ UNCHANGED <<mark, ended, text, pc, rpc, fails>>

\* removal route: delete files, removeDocument, delete text again
R1 == rpc = "idle" /\ status \in {"processing", "ready", "failed"} /\ text' = FALSE /\ ended' = {}
      /\ rpc' = "r2" /\ UNCHANGED <<status, mark, pc, fails, dlq>>
R2 == rpc = "r2" /\ status' = "removed" /\ rpc' = "r3" /\ UNCHANGED <<mark, ended, text, pc, fails, dlq>>
R3 == rpc = "r3" /\ text' = FALSE /\ ended' = {} /\ rpc' = "done" /\ UNCHANGED <<status, mark, pc, fails, dlq>>

Quiet == /\ \A d \in Deliveries : pc[d] = "done"
         /\ rpc \in {"idle", "done"} /\ dlq = "done"
Done == Quiet /\ UNCHANGED vars

Next == \/ \E d \in Deliveries : Find(d) \/ Start(d) \/ EndOk(d) \/ EndFail(d) \/ Put(d)
                                 \/ FinishOk(d) \/ FinishThrows(d) \/ Check(d)
        \/ Abandon \/ R1 \/ R2 \/ R3 \/ Done
Spec == Init /\ [][Next]_vars

TypeOK == status \in {"processing", "ready", "failed", "removed"} /\ text \in BOOLEAN
\* Promise: once everything settles, text is stored only for a document ready for review.
NoOrphanText == Quiet => (text => status = "ready")
\* Promise: a document never stays processing once nothing will touch it.
NeverStuck == Quiet => status # "processing"
NoTextAfterRemoval == Quiet => (status = "removed" => ~text)
====
