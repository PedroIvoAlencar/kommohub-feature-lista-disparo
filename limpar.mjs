import fs from 'node:fs';
const p = '/app/api/openapi.yaml';
let c = fs.readFileSync(p, 'utf8');

// Substitui aspas curvas, travessões e reticências específicas
c = c.replace(/[‘’]/g, "'").replace(/[“”]/g, '"');
c = c.replace(/[—–]/g, '-').replace(/…/g, '...');

// A MÁGICA AQUI: Substitui QUALQUER caractere que não seja ASCII 
// (que não esteja entre o código 32 e 126) por um caractere seguro.
// Isso remove os "Ã³", "â€”", aspas invisíveis, etc.
c = c.replace(/[^\x20-\x7E\n\r\t]/g, '');

fs.writeFileSync(p, c, 'utf8');
console.log('✅ openapi.yaml 100% limpo (ASCII puro)!');
