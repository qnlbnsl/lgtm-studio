import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import test from 'node:test';
import { extractMessages } from './messages.mjs';

const babel = createRequire(new URL('../../../client/ui/package.json', import.meta.url))('@babel/core');
const other = Array.from({length:1000}, (_,i) => '"sample.' + i + '":"value",').join('');
const read = 'function translate(k){let value=words[k];return value}';
const source = (entries, lookup=read) => 'var words={' + entries + other + '};' + lookup;

test('Only the catalog declaration and the one lookup change', async () => {
  const prefix = 'let marker="words[k]";', suffix = 'function local(words){return words[0]}';
  const input = prefix + source('"creation.title":`Create a new repository`,"more.rows":{one:`one`,other:"many"},"sample.lines":"a\\nb",') + suffix;
  const { website, messages } = extractMessages(input, babel);
  assert.equal(website, prefix + 'import words from"./website.messages.mjs";' + read.replace('words[k]', 'words(k)') + suffix);
  assert.equal(messages, [
    'const messages={__proto__:null,',
    '"creation.title":()=>"Create a new repository",',
    '"more.rows":{"one":"one","other":"many"},',
    '"sample.lines":()=>"a\\nb",',
    ...Array.from({length:1000}, (_,i) => '"sample.' + i + '":()=>"value",'),
    '};',
    'export default function message(key){const value=messages[key];return typeof value==="function"?value():value}',
    '',
  ].join('\n'));
  const {default:lookup} = await import('data:text/javascript;base64,' + Buffer.from(messages).toString('base64'));
  assert.equal(lookup('creation.title'), 'Create a new repository');
  assert.equal(lookup('sample.lines'), 'a\nb');
  assert.deepEqual(lookup('more.rows'), {one:'one', other:'many'});
  for (const key of ['sample.missing','__proto__','constructor','toString']) assert.equal(lookup(key), undefined);
});

test('Reject executable values, ambiguous objects and extra catalog uses', () => {
  for (const entry of [
    '"__proto__":"x",', '"sample.0":"x",', '"test.key":run(),', '["test.key"]:"x",', '...other,',
    '"test.key":`hello ${name}`,', '"test.key":{one:"a",many:"b"},', '"test.key":{one:"a",one:"b"},',
    '"test.key":{one:"a",other:run()},', '"test.key":{one:"a",other:"b",extra:"c"},',
  ]) assert.throws(() => extractMessages(source(entry), babel), /catalog/, entry);
  for (const lookup of ['', read+'use(words)', read+'words={}', read+'use(words[k])', read.replace('words[k]', 'words.key'),
    read.replace('words[k]', 'words[k()]'), 'function write(k){words[k]=1}', 'function unbound(){let value=words[missing]}', 'let k="a",value=words[k]']) {
    assert.throws(() => extractMessages(source('',lookup), babel), /catalog/, lookup);
  }
  assert.throws(() => extractMessages(read, babel), /catalog/);
  assert.throws(() => extractMessages(source('')+'var second={'+other+'};', babel), /catalog/);
});
