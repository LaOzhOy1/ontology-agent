const MAX_TTL_FILE_BYTES = 20 * 1024 * 1024;

export class TTLFileError extends Error {
  constructor(code) {
    super(code);
    this.name = "TTLFileError";
    this.code = code;
  }
}

export async function readOntologyFilePair(ontologyFile, mappingFile) {
  if (!ontologyFile) throw new TTLFileError("ontologyRequired");
  if (!mappingFile) throw new TTLFileError("mappingRequired");
  const [ontology, mapping] = await Promise.all([
    readTTLFile(ontologyFile, "ontology"),
    readTTLFile(mappingFile, "mapping"),
  ]);
  return { ontology, mapping };
}

export async function readTTLFile(file, role) {
  const fileName = String(file?.name ?? "").trim();
  if (!fileName.toLowerCase().endsWith(".ttl")) throw new TTLFileError(`${role}Extension`);
  if (Number(file?.size ?? 0) > MAX_TTL_FILE_BYTES) throw new TTLFileError(`${role}TooLarge`);
  const content = await file.text();
  validateTTLContent(content, role);
  return {
    file_name: fileName,
    content,
    media_type: "text/turtle",
    sha256: await sha256Text(content),
  };
}

export function validateTTLContent(content, role) {
  if (typeof content !== "string" || !content.trim()) throw new TTLFileError(`${role}Empty`);
  if (new TextEncoder().encode(content).byteLength > MAX_TTL_FILE_BYTES) {
    throw new TTLFileError(`${role}TooLarge`);
  }
  const lower = content.toLowerCase();
  if (!lower.includes("@prefix") && !lower.includes("prefix ")) {
    throw new TTLFileError(`${role}InvalidTurtle`);
  }
  if (role === "ontology" && ![
    "owl:class",
    "owl:ontology",
    "owl:objectproperty",
    "owl:datatypeproperty",
    "rdfs:class",
  ].some((marker) => lower.includes(marker))) {
    throw new TTLFileError("ontologyDeclarationsMissing");
  }
  if (role === "mapping" && (
    !lower.includes("http://www.w3.org/ns/r2rml#") || !lower.includes("triplesmap")
  )) {
    throw new TTLFileError("mappingR2RMLMissing");
  }
}

async function sha256Text(content) {
  if (!globalThis.crypto?.subtle) return "";
  const digest = await globalThis.crypto.subtle.digest("SHA-256", new TextEncoder().encode(content));
  return [...new Uint8Array(digest)].map((byte) => byte.toString(16).padStart(2, "0")).join("");
}
