export namespace database {
	
	export class Service {
	
	
	    static createFrom(source: any = {}) {
	        return new Service(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	
	    }
	}

}

export namespace models {
	
	export class Repo {
	    id: number;
	    github_id: number;
	    name: string;
	    url: string;
	    local_path: string;
	    status: string;
	    size_kb: number;
	    // Go type: time
	    last_sync: any;
	
	    static createFrom(source: any = {}) {
	        return new Repo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.github_id = source["github_id"];
	        this.name = source["name"];
	        this.url = source["url"];
	        this.local_path = source["local_path"];
	        this.status = source["status"];
	        this.size_kb = source["size_kb"];
	        this.last_sync = this.convertValues(source["last_sync"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

